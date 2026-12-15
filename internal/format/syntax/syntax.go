// Package syntax builds the lossless declaration tree that easyp format
// prints. Tokens come from the easyprotoc lexer; whitespace is the gap between
// token spans, so the token stream plus its gaps reproduces the source byte
// for byte. Comments are tokens that belong to no declaration: they sit
// between or inside declaration token ranges and are reached through the
// token stream.
//
// The parser is a port of protocompile's experimental parser at the
// reference commit, including its error recovery, so that broken sources
// produce the tree the reference buf formats; see parse.go and legalize.go.
package syntax

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"

	"github.com/easyp-tech/easyprotoc/lexer"
)

// DeclKind classifies a declaration by its leading keyword.
type DeclKind uint8

const (
	_ DeclKind = iota
	// DeclSyntax is `syntax = "...";`.
	DeclSyntax
	// DeclEdition is `edition = "...";`.
	DeclEdition
	// DeclPackage is `package a.b;`.
	DeclPackage
	// DeclImport is `import [public|weak|option] "path";`.
	DeclImport
	// DeclOption is `option name = value;`.
	DeclOption
	// DeclRange is `reserved ...;` or `extensions ...;`.
	DeclRange
	// DeclDef is any other declaration: message, enum, service, oneof,
	// extend, rpc, field, enum value or group.
	DeclDef
	// DeclEmpty is a stray `;`.
	DeclEmpty
	// DeclBody is a `{ ... }` block without a definition in front of it.
	DeclBody
)

// Decl is one declaration. Start and End delimit its tokens [Start, End),
// including its body and terminating `;`, and never start or end with a
// comment. Tokens the parser skipped as unexpected belong to no
// declaration.
type Decl struct {
	Kind       DeclKind
	Start, End int
	// Header is the typed form of the declaration, nil for DeclEmpty and
	// DeclBody.
	Header *Header
	// Body is the `{ ... }` block of a definition or a DeclBody, nil when
	// the declaration has none.
	Body *Body
}

// Body is a `{ ... }` block with its nested declarations.
type Body struct {
	// Open and Close are the token indices of `{` and `}`. The `}` of a
	// body left unclosed is a zero-length token at the end of the file.
	Open, Close int
	Decls       []Decl
}

// File is a parsed source file.
type File struct {
	src []byte
	ts  *lexer.TokenStream
	// lines holds the byte offset of every line start.
	lines []uint32
	// match is the partner of every fused token pair: brackets, the angle
	// brackets of map types and message literals, and the first and last
	// string of adjacent strings; -1 otherwise.
	match   []int32
	errs    []Error
	corrupt bool
	Decls   []Decl
}

// Error is a syntax error at a 1-based line and byte column.
type Error struct {
	Line, Column int
	Message      string
	offset       uint32
}

// Error implements error.
func (e *Error) Error() string {
	return fmt.Sprintf("%d:%d: %s", e.Line, e.Column, e.Message)
}

// Parse lexes src and builds its declaration tree, recovering from syntax
// errors like protocompile's parser does. The only error it returns is a
// lexer failure (a file larger than 4 GiB); syntax errors are reported by
// Errors and Corrupt.
func Parse(src []byte) (*File, error) {
	t, err := tokenize(src)
	if err != nil {
		return nil, fmt.Errorf("tokenize: %w", err)
	}
	f := &File{src: src, ts: t.out, match: t.match, lines: lineStarts(src)}
	if len(f.match) != f.Len() {
		f.match = slices.Repeat([]int32{-1}, f.Len())
	}
	stringErrs := f.fuseStrings()
	p := &parser{f: f, errs: append(t.errs, stringErrs...)}
	p.parseFile()
	p.legalize()
	f.finishErrors(p.errs)
	return f, nil
}

func lineStarts(src []byte) []uint32 {
	lines := []uint32{0}
	for i, c := range src {
		if c == '\n' {
			lines = append(lines, uint32(i+1))
		}
	}
	return lines
}

// Errors returns the syntax errors sorted by position, like buf prints them.
func (f *File) Errors() []Error { return f.errs }

// Corrupt reports whether some top-level definition is corrupt: protocompile
// cannot interpret it as any kind of definition, and the reference buf
// rejects the file instead of formatting it.
func (f *File) Corrupt() bool { return f.corrupt }

// Header returns the typed header of d, nil for DeclEmpty and DeclBody.
func (f *File) Header(d *Decl) *Header { return d.Header }

// fuseStrings pairs the first and last string of every run of adjacent
// strings, skipping comments, like protocompile's lexer fuseStrings, and
// reports a later string whose prefix differs from the first one's.
func (f *File) fuseStrings() []Error {
	var errs []Error
	first, last := -1, -1
	flush := func() {
		if first >= 0 && last > first {
			f.match[first], f.match[last] = int32(last), int32(first)
		}
		first, last = -1, -1
	}
	for i := range f.Len() {
		switch {
		case f.IsComment(i):
		case f.Kind(i) == lexer.KindString:
			if first < 0 {
				first = i
			} else if prefix := stringPrefix(f.Text(i)); len(prefix) > 0 && !bytes.Equal(prefix, stringPrefix(f.Text(first))) {
				errs = append(errs, Error{offset: f.ts.Starts[i], Message: "implicitly-concatenated string has incompatible prefix"})
			}
			last = i
		default:
			flush()
		}
	}
	flush()
	return errs
}

// stringPrefix returns the prefix of a string literal such as b"...".
func stringPrefix(text []byte) []byte {
	if i := bytes.IndexAny(text, `"'`); i > 0 {
		return text[:i]
	}
	return nil
}

// finishErrors converts error offsets to positions and sorts the errors like
// buf: by line, column and message, without duplicates.
func (f *File) finishErrors(errs []Error) {
	for i := range errs {
		e := &errs[i]
		line := lineOf(f.lines, e.offset)
		e.Line, e.Column = line+1, int(e.offset-f.lines[line])+1
	}
	slices.SortStableFunc(errs, func(a, b Error) int {
		return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column), cmp.Compare(a.Message, b.Message))
	})
	f.errs = slices.CompactFunc(errs, func(a, b Error) bool {
		return a.Line == b.Line && a.Column == b.Column && a.Message == b.Message
	})
}

// Len returns the number of tokens.
func (f *File) Len() int { return f.ts.Len() }

// Kind returns the lexical kind of token i.
func (f *File) Kind(i int) lexer.Kind { return f.ts.Kinds[i] }

// Text returns the source bytes of token i.
func (f *File) Text(i int) []byte {
	start := f.ts.Starts[i]
	return f.src[start : start+f.ts.Lens[i]]
}

// Span returns the byte range [start, end) of token i.
func (f *File) Span(i int) (start, end int) {
	return int(f.ts.Starts[i]), int(f.ts.Starts[i] + f.ts.Lens[i])
}

// Match returns the partner of a fused token (an open or close bracket, or
// the first or last of adjacent strings), -1 for other tokens.
func (f *File) Match(i int) int { return int(f.match[i]) }

// Is reports whether token i is the punctuation or identifier s.
func (f *File) Is(i int, s string) bool {
	if i < 0 || i >= f.Len() {
		return false
	}
	k := f.Kind(i)
	return (k == lexer.KindPunct || k == lexer.KindIdent) && string(f.Text(i)) == s
}

// IsComment reports whether token i is a comment.
func (f *File) IsComment(i int) bool {
	k := f.Kind(i)
	return k == lexer.KindLineComment || k == lexer.KindBlockComment
}

// IsSkippable reports whether the parser skips token i like whitespace: a
// comment or an unrecognized byte run. Unrecognized runs are never printed.
func (f *File) IsSkippable(i int) bool {
	return f.IsComment(i) || f.Kind(i) == lexer.KindError
}

// Gap returns the bytes between token i-1 and token i: whitespace, and on
// broken sources characters the lexer treats as whitespace; Gap(Len()) is
// what follows the last token. The first gap includes a leading byte order
// mark.
func (f *File) Gap(i int) []byte {
	var from uint32
	if i > 0 {
		from = f.ts.Starts[i-1] + f.ts.Lens[i-1]
	}
	to := uint32(len(f.src))
	if i < f.Len() {
		to = f.ts.Starts[i]
	}
	return f.src[from:to]
}

// Line returns the 0-based line of token i.
func (f *File) Line(i int) int {
	return lineOf(f.lines, f.ts.Starts[i])
}

// Between returns the source bytes between the end of token i and the start
// of token j, comments included.
func (f *File) Between(i, j int) []byte {
	return f.src[f.ts.Starts[i]+f.ts.Lens[i] : f.ts.Starts[j]]
}

// NewlinesBefore counts line breaks in the gap before token i.
func (f *File) NewlinesBefore(i int) int {
	return bytes.Count(f.Gap(i), []byte{'\n'})
}

// AppendSource appends the source reconstructed from the token stream,
// emitting every token and gap in order, and returns the extended buffer.
// It equals the parsed source byte for byte.
func (f *File) AppendSource(dst []byte) []byte {
	for i := range f.Len() {
		dst = append(dst, f.Gap(i)...)
		dst = append(dst, f.Text(i)...)
	}
	return append(dst, f.Gap(f.Len())...)
}

// lineOf returns the 0-based line containing offset.
func lineOf(lines []uint32, offset uint32) int {
	lo, hi := 0, len(lines)
	for hi-lo > 1 {
		mid := (lo + hi) / 2
		if lines[mid] <= offset {
			lo = mid
		} else {
			hi = mid
		}
	}
	return lo
}
