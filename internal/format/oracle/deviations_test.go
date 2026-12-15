package oracle_test

import (
	"bytes"
	"cmp"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/easyp-tech/easyprotoc/lexer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/easyp-tech/easyp/internal/format"
	"github.com/easyp-tech/easyp/internal/format/syntax"
)

// deviationsDir holds EasyP's expected output for the corpus cases on which
// it fixes a buf defect (deviations 6-9), mirroring the corpus paths.
const deviationsDir = "../testdata/deviations"

// deviations describes the fragments of a source that hit the buf defects
// EasyP fixes (deviations 6-9 of easyp-tech/easyp#259). On such inputs
// EasyP's output differs from the oracle's on purpose, but only in what each
// deviation changes: mask normalizes exactly that in both outputs.
type deviations struct {
	// found holds the numbers of the deviations the source hits.
	found map[int]bool
	// comments are the comments next to a message literal separator
	// (deviation 7) in source order; buf drops them.
	comments [][]byte
	// followers are the comments right after a separator with dropped
	// comments before it (deviation 7); EasyP moves them to their own line.
	followers [][]byte
	// options are the names of top-level options with spaces or comments
	// in the name (deviation 6), without whitespace; buf orders these
	// options by their source text.
	options map[string]bool
	// paths are the compound import paths (deviation 9) with the comments
	// before and in them, as their tokens; see pathTokens.
	paths [][]string
	// equals are the `=` tokens of message literal fields (deviation 8),
	// as the tokens around them; see equalsContext.
	equals []string
}

// first returns the lowest deviation number found, 0 for none.
func (d deviations) first() int {
	first := 0
	for n := range d.found {
		if first == 0 || n < first {
			first = n
		}
	}
	return first
}

// findDeviations finds the fragments of f that hit deviations 6-9: an option
// name with spaces or comments, a comment before a message literal
// separator, `=` in a message literal field, a compound import path.
func findDeviations(f *syntax.File) deviations {
	d := deviations{found: map[int]bool{}, options: map[string]bool{}}
	walkDeviations(f, func(n, first, last int) {
		d.found[n] = true
		switch n {
		case 6:
			d.options[nameKey(f, first, last)] = true
		case 7:
			d.comments = append(d.comments, f.Text(first))
		case 8:
			d.equals = append(d.equals, equalsContext(f, first))
		case 9:
			d.paths = append(d.paths, pathTokens(f, pathStart(f, first), last))
		}
	})
	walkDicts(f, func(e *syntax.Expr) {
		for _, sep := range e.Seps {
			if sep <= 0 || sep+1 >= f.Len() || !f.IsComment(sep+1) {
				continue
			}
			for c := sep - 1; c > 0 && f.IsSkippable(c); c-- {
				if f.IsComment(c) {
					d.followers = append(d.followers, f.Text(sep+1))
					break
				}
			}
		}
	})
	return d
}

// nameKey returns the tokens first to last of f without whitespace, also
// inside comments, and without unrecognized bytes, which are not printed.
func nameKey(f *syntax.File, first, last int) string {
	var key []byte
	for i := first; i <= last; i++ {
		if f.Kind(i) != lexer.KindError {
			key = append(key, withoutSpace(f.Text(i))...)
		}
	}
	return string(key)
}

// walkDeviations calls visit with the first and last token of every
// deviation fragment of f: for deviation 6 the option name, for 7 each
// comment before a separator, for 8 the `=` token, for 9 the strings of the
// import path.
func walkDeviations(f *syntax.File, visit func(n, first, last int)) {
	walkDicts(f, func(e *syntax.Expr) {
		for i := range e.Elems {
			field := &e.Elems[i]
			if field.Kind == syntax.ExprField && field.Tok >= 0 && f.Is(field.Tok, "=") {
				visit(8, field.Tok, field.Tok)
			}
			// Comments before an explicit separator, also with
			// unrecognized bytes between them, which are not printed.
			if sep := e.Seps[i]; sep > 0 {
				for c := sep - 1; c > 0 && f.IsSkippable(c); c-- {
					if f.IsComment(c) {
						visit(7, c, c)
					}
				}
			}
		}
	})
	var decls func(ds []syntax.Decl, top bool)
	decls = func(ds []syntax.Decl, top bool) {
		for i := range ds {
			d := &ds[i]
			if d.Body != nil {
				decls(d.Body.Decls, false)
			}
			h := d.Header
			if h == nil {
				continue
			}
			if v := h.Value; d.Kind == syntax.DeclImport && v != nil && v.IsCompound() {
				visit(9, v.Tok, v.Last)
			}
			if top && d.Kind == syntax.DeclOption && spacedName(f, h.Name) {
				visit(6, h.Name.First(), h.Name.Last())
			}
		}
	}
	decls(f.Decls, true)
}

// walkDicts calls visit for every message literal of f, outer ones first.
func walkDicts(f *syntax.File, visit func(e *syntax.Expr)) {
	var expr func(e *syntax.Expr)
	expr = func(e *syntax.Expr) {
		if e == nil {
			return
		}
		if e.Kind == syntax.ExprDict {
			visit(e)
		}
		expr(e.X)
		expr(e.Y)
		for i := range e.Elems {
			expr(&e.Elems[i])
		}
	}
	var decls func(ds []syntax.Decl)
	decls = func(ds []syntax.Decl) {
		for i := range ds {
			d := &ds[i]
			if h := d.Header; h != nil {
				expr(h.Value)
				for j := range h.Ranges {
					expr(&h.Ranges[j])
				}
				if h.Options != nil {
					for j := range h.Options.Entries {
						expr(h.Options.Entries[j].Value)
					}
				}
			}
			if d.Body != nil {
				decls(d.Body.Decls)
			}
		}
	}
	decls(f.Decls)
}

// edit replaces the byte range [start, end) of a formatted output with text.
type edit struct {
	start, end int
	text       []byte
}

// mask returns a formatted output with what deviations d change normalized,
// so that EasyP's and the oracle's outputs of the same source can be
// compared everywhere else and in the tokens of the fragments themselves:
// the space before `=` in message literal fields is removed (deviation 8), a
// compound import path is respelled as its tokens separated by single
// spaces, comments as their trimmed text (deviation 9), the comments buf
// drops are removed with the space before them, and so is the space before a
// comment EasyP moves to its own line after them (deviation 7), and the
// top-level options with spaced names, which buf orders differently, are
// moved after the rest in sorted order (deviation 6). An output that does not
// parse is returned as is.
func (d deviations) mask(out []byte) []byte {
	f, err := syntax.Parse(out)
	if err != nil {
		return out
	}
	var edits []edit
	if d.found[8] {
		// The `=` tokens are found in the message literals of the parsed
		// output, and those not found there by the field name before them,
		// because buf's output of a broken file may not parse back into the
		// same message literals.
		equals := counts(d.equals)
		done := map[int]bool{}
		cutBefore := func(i int) {
			key := equalsContext(f, i)
			if done[i] || equals[key] == 0 {
				return
			}
			equals[key]--
			done[i] = true
			_, end := f.Span(i - 1)
			start, _ := f.Span(i)
			edits = append(edits, edit{start: end, end: start})
		}
		walkDeviations(f, func(n, tok, _ int) {
			if n == 8 {
				cutBefore(tok)
			}
		})
		for i := 1; i < f.Len(); i++ {
			if f.Is(i, "=") {
				cutBefore(i)
			}
		}
	}
	if d.found[9] {
		edits = append(edits, d.importPaths(f)...)
	}
	if d.found[7] {
		edits = append(edits, d.droppedComments(f)...)
	}
	masked := replace(out, edits)
	if d.found[6] {
		masked = d.moveOptions(masked)
	}
	return masked
}

// pathTokens spells the tokens first to last of a compound import path with
// pathToken, leaving out unrecognized bytes, which are not printed.
func pathTokens(f *syntax.File, first, last int) []string {
	var toks []string
	for i := first; i <= last; i++ {
		if f.Kind(i) != lexer.KindError {
			toks = append(toks, pathToken(f, i))
		}
	}
	return toks
}

// pathToken spells token i of a compound import path: a string as it is, a
// comment as its trimmed text.
func pathToken(f *syntax.File, i int) string {
	tok := f.Text(i)
	switch f.Kind(i) {
	case lexer.KindLineComment:
		tok = bytes.TrimSpace(tok[2:])
	case lexer.KindBlockComment:
		tok = bytes.TrimSpace(tok[2 : len(tok)-2])
	}
	return string(tok)
}

// pathStart returns the first token of the compound import path starting
// with the string tok, the comments before it included.
func pathStart(f *syntax.File, tok int) int {
	before := tok - 1
	for before > 0 && f.IsSkippable(before) {
		before--
	}
	return before + 1
}

// importPaths returns the edits that respell each compound import path of d
// found in the formatted output f as its tokens, each after a single space:
// buf breaks the line before every string, EasyP keeps the path on one line
// and rewrites `//` comments. A path is found by its tokens rather than by
// parsing, because buf's output of a broken file may not parse back into the
// same declarations; a path whose tokens EasyP changed is not found.
func (d deviations) importPaths(f *syntax.File) []edit {
	var toks []int
	for i := range f.Len() {
		if f.Kind(i) != lexer.KindError {
			toks = append(toks, i)
		}
	}
	used := make([]bool, len(toks))
	var edits []edit
	for _, path := range d.paths {
		for s := 0; s+len(path) <= len(toks); s++ {
			matches := true
			for j, want := range path {
				if used[s+j] || pathToken(f, toks[s+j]) != want {
					matches = false
					break
				}
			}
			if !matches {
				continue
			}
			start := 0
			if first := toks[s]; first > 0 {
				_, start = f.Span(first - 1)
			}
			_, end := f.Span(toks[s+len(path)-1])
			edits = append(edits, edit{start: start, end: end, text: []byte(" " + strings.Join(path, " "))})
			for j := range path {
				used[s+j] = true
			}
			break
		}
	}
	return edits
}

// droppedComments returns the edits that remove from the message literals
// of f for deviation 7 the comments of d, matched by text, each with the
// space before it, and the space before each follower of d.
func (d deviations) droppedComments(f *syntax.File) []edit {
	var edits []edit
	dropped := counts(d.comments)
	followers := counts(d.followers)
	done := map[int]bool{}
	cut := func(i int) {
		if done[i] || !f.IsComment(i) {
			return
		}
		_, start := f.Span(i - 1)
		begin, end := f.Span(i)
		text := string(f.Text(i))
		switch {
		case dropped[text] > 0:
			dropped[text]--
			edits = append(edits, edit{start: start, end: end})
		case followers[text] > 0:
			followers[text]--
			edits = append(edits, edit{start: start, end: begin})
		default:
			return
		}
		done[i] = true
	}
	walkDicts(f, func(e *syntax.Expr) {
		// An unclosed literal of a broken file runs to the end.
		end := e.Close
		if end < 0 {
			end = f.Len()
		}
		for i := e.Tok + 1; i < end; i++ {
			cut(i)
		}
	})
	// buf's output of a broken file may not parse back into the same
	// message literals: the comments left are matched anywhere.
	for i := 1; i < f.Len(); i++ {
		cut(i)
	}
	return edits
}

func counts[T []byte | string](texts []T) map[string]int {
	n := map[string]int{}
	for _, text := range texts {
		n[string(text)]++
	}
	return n
}

// equalsContext identifies the `=` token i by the field name before it,
// comments and unrecognized bytes skipped. What follows is not used: on a
// broken file it may be unrecognized bytes, which are not printed.
func equalsContext(f *syntax.File, i int) string {
	prev := i - 1
	for prev >= 0 && f.IsSkippable(prev) {
		prev--
	}
	if prev < 0 {
		return ""
	}
	// A message literal before `=` in a broken file is printed with
	// braces whatever brackets it was written with.
	if f.Is(prev, ">") {
		return "}"
	}
	return string(f.Text(prev))
}

// replace applies the non-overlapping edits to out.
func replace(out []byte, edits []edit) []byte {
	edits = slices.Clone(edits)
	slices.SortFunc(edits, func(a, b edit) int { return cmp.Compare(a.start, b.start) })
	var masked []byte
	at := 0
	for _, e := range edits {
		if e.start < at {
			continue
		}
		masked = append(masked, out[at:e.start]...)
		masked = append(masked, e.text...)
		at = e.end
	}
	return append(masked, out[at:]...)
}

// moveOptions moves the top-level options of out whose names are among the
// options of d, each with the comment lines right before it, after the rest
// of out in sorted order: the outputs must agree on the rest, including the
// order of the other options, and on these options as a multiset. Options
// are found by line because an option broken by a syntax error may not parse
// back.
func (d deviations) moveOptions(out []byte) []byte {
	lines := bytes.SplitAfter(out, []byte("\n"))
	var rest []byte
	var moved [][]byte
	for i := 0; i < len(lines); {
		chunk := optionChunk(lines, i)
		if chunk == 0 {
			rest = append(rest, lines[i]...)
			i++
			continue
		}
		text := bytes.Join(lines[i:i+chunk], nil)
		if d.options[lineOptionName(lines[i+leadingComments(lines, i)])] {
			moved = append(moved, text)
		} else {
			rest = append(rest, text...)
		}
		i += chunk
	}
	slices.SortFunc(moved, bytes.Compare)
	rest = append(rest, "\n// deviation 6 options:\n"...)
	for _, text := range moved {
		rest = append(rest, text...)
	}
	return rest
}

// lineOptionName returns the name of the formatted option on line without
// whitespace: what follows `option ` up to ` = `, or up to the final `;` of
// an option without a value in a broken file.
func lineOptionName(line []byte) string {
	name, _, found := bytes.Cut(bytes.TrimPrefix(line, []byte("option ")), []byte(" = "))
	name = withoutSpace(name)
	if !found {
		name = bytes.TrimSuffix(name, []byte(";"))
	}
	return string(name)
}

// withoutSpace returns text without ASCII whitespace.
func withoutSpace(text []byte) []byte {
	return bytes.Map(func(r rune) rune {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\v' || r == '\f' {
			return -1
		}
		return r
	}, text)
}

// leadingComments returns the number of comment lines starting at lines[i].
func leadingComments(lines [][]byte, i int) int {
	j := i
	for j < len(lines) && (bytes.HasPrefix(lines[j], []byte("//")) || bytes.HasPrefix(lines[j], []byte("/*"))) {
		j++
	}
	return j - i
}

// optionChunk returns the number of lines of the top-level option starting
// at lines[i], with its leading comment lines, or 0.
func optionChunk(lines [][]byte, i int) int {
	j := i + leadingComments(lines, i)
	if j == len(lines) || !bytes.HasPrefix(lines[j], []byte("option ")) {
		return 0
	}
	j++
	for j < len(lines) && len(lines[j]) > 0 && (lines[j][0] == ' ' || lines[j][0] == '\t' || lines[j][0] == '}') {
		j++
	}
	return j - i
}

// spacedName reports whitespace or a comment between the tokens of an
// option name.
func spacedName(f *syntax.File, name syntax.Path) bool {
	if name.IsZero() {
		return false
	}
	for i := name.First() + 1; i <= name.Last(); i++ {
		if f.IsComment(i) || len(f.Gap(i)) > 0 {
			return true
		}
	}
	return false
}

// TestDeviationDetectsCorpusDeviations checks that findDeviations recognizes
// every corpus case with a deviation expected output, so the fuzz target
// tells these defects from real mismatches.
func TestDeviationDetectsCorpusDeviations(t *testing.T) {
	t.Parallel()
	found := 0
	err := filepath.WalkDir(deviationsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(deviationsDir, path)
		if err != nil {
			return err
		}
		input := filepath.Join(corpusDir, strings.TrimSuffix(rel, ".golden")+".proto")
		src, err := os.ReadFile(input)
		if err != nil {
			return err
		}
		parsed, err := syntax.Parse(src)
		if err != nil {
			return err
		}
		found++
		assert.NotZero(t, findDeviations(parsed).first(), "%s: no deviation detected", filepath.ToSlash(rel))
		// With the deviation fragments masked, EasyP's output equals
		// the oracle's.
		skip, err := compareWithOracle(src, format.Source)
		assert.NoError(t, err, filepath.ToSlash(rel))
		assert.Empty(t, skip, filepath.ToSlash(rel))
		return nil
	})
	require.NoError(t, err)
	assert.NotZero(t, found)
}
