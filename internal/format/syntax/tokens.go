package syntax

import (
	"bytes"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/easyp-tech/easyprotoc/lexer"
)

// Tokens come from the easyprotoc lexer. On valid sources its tokens are the
// tokens protocompile's lexer produces; on broken sources the two disagree
// in ways the protobuf language spec leaves open (both inputs are invalid),
// and the reference formatter's output depends on protocompile's view. The
// tokenizer below absorbs those differences: wherever an easyprotoc token
// may not be a protocompile token (lexer errors, numbers, identifiers
// touching non-ASCII text or quotes), it re-scans the source with
// protocompile's rules (experimental/internal/lexer/loop.go, string.go,
// number.go at the reference commit) and replaces the easyprotoc tokens the
// re-scanned token covers.
//
// After tokenizing, the kinds mean:
//   - KindIdent, KindInt, KindFloat, KindString, KindPunct,
//     KindLineComment, KindBlockComment: what protocompile's parser sees as
//     identifiers, numbers (malformed ones included), strings (unterminated
//     or with bad escapes included), punctuation (including `@ # $ ~ * % ! ?`
//     and `&&` `||`) and comments (an unterminated block comment included);
//   - KindError: an unrecognized run of bytes, skipped by the parser like
//     whitespace and never printed.

// tokenizer builds the protocompile-equivalent token stream of a file.
type tokenizer struct {
	src  []byte
	out  *lexer.TokenStream
	errs []Error
	// raw is the easyprotoc stream of src[base:].
	raw  *lexer.TokenStream
	base uint32
	// match is the partner of every fused bracket, -1 otherwise.
	match []int32
	// unparsed reports a file protocompile does not lex at all because it
	// is not UTF-8 text.
	unparsed bool
}

func tokenize(src []byte) (*tokenizer, error) {
	t := &tokenizer{src: src, out: lexer.NewTokenStream(len(src)/4, 0)}
	if !t.prelude() {
		t.unparsed = true
		return t, nil
	}
	t.raw = lexer.NewTokenStream(len(src)/4, 64)
	if err := lexer.Lex(src, t.raw); err != nil {
		return nil, err
	}
	// cursor is the source offset up to which tokens were emitted.
	cursor := uint32(0)
	for i := 0; i < t.raw.Len(); i++ {
		start := t.base + t.raw.Starts[i]
		end := start + t.raw.Lens[i]
		if start < cursor {
			if end > cursor {
				// A re-scanned token ended inside this easyprotoc token:
				// lex the rest of the source again from there.
				if err := t.relex(cursor); err != nil {
					return nil, err
				}
				i = -1
			}
			continue
		}
		kind := t.raw.Kinds[i]
		if !t.suspicious(kind, start, end) {
			t.out.Push(kind, start, end-start)
			cursor = end
			continue
		}
		cursor = t.scan(start, kind, end)
	}
	n := t.out.Len()
	bad := t.trailingUnrecognized()
	t.match = fuseBrackets(t.src, t.out, &t.errs)
	if bad && t.out.Len() == n {
		start := t.out.Starts[n-1]
		t.out.Kinds, t.out.Starts, t.out.Lens = t.out.Kinds[:n-1], t.out.Starts[:n-1], t.out.Lens[:n-1]
		t.match = t.match[:n-1]
		t.errs = slices.DeleteFunc(t.errs, func(e Error) bool { return e.offset == start && e.Message == "unrecognized token" })
	}
	return t, nil
}

func (t *tokenizer) relex(from uint32) error {
	t.base = from
	t.raw.Reset()
	return lexer.Lex(t.src[from:], t.raw)
}

// prelude mirrors protocompile's lexPrelude: files that are not UTF-8 text
// produce no tokens at all.
func (t *tokenizer) prelude() bool {
	src := t.src
	if len(src) == 0 {
		return true
	}
	if bytes.HasPrefix(src, []byte("\xfe\xff")) || bytes.HasPrefix(src, []byte("\xff\xfe")) ||
		len(src) >= 2 && (src[0] == 0 || src[1] == 0) {
		// protocompile reports this without a position; buf prints nothing
		// for such diagnostics.
		return false
	}
	if utf8.Valid(src) {
		return true
	}
	idx, count := -1, 0
	for i := 0; i < len(src); {
		r, n := utf8.DecodeRune(src[i:])
		if r == utf8.RuneError && n <= 1 {
			if idx < 0 {
				idx = i
			}
			count++
		}
		i += max(n, 1)
	}
	if float64(count)/float64(len(src)) < 0.2 {
		t.errorAt(uint32(idx), "input appears to be encoded with UTF-8, but found invalid byte")
	}
	return false
}

func (t *tokenizer) errorAt(offset uint32, msg string) {
	t.errs = append(t.errs, Error{offset: offset, Message: msg})
}

// suspicious reports whether an easyprotoc token may differ from the token
// protocompile lexes at the same offset.
func (t *tokenizer) suspicious(kind lexer.Kind, start, end uint32) bool {
	src := t.src
	switch kind {
	case lexer.KindError, lexer.KindInt, lexer.KindFloat:
		return true
	case lexer.KindIdent:
		if int(end) >= len(src) {
			return false
		}
		next := src[end]
		return next >= utf8.RuneSelf || next == '"' || next == '\'' && isStringAffix(src[start:end])
	case lexer.KindString:
		// `""` directly followed by a quote opens a triple-quoted string.
		return end-start == 2 && int(end) < len(src) && src[end] == src[start]
	}
	return false
}

func isStringAffix(ident []byte) bool {
	switch string(ident) {
	case "r", "b", "rb":
		return true
	}
	return false
}

// keywords are the words protocompile lexes as soft keywords (Protobuf and
// CEL words). A keyword directly followed by a quote stays an identifier;
// any other identifier directly followed by `"` becomes the prefix of a
// string token.
var keywords = map[string]bool{
	"syntax": true, "edition": true, "import": true, "weak": true, "public": true,
	"package": true, "message": true, "enum": true, "service": true, "extend": true,
	"option": true, "group": true, "oneof": true, "extensions": true, "reserved": true,
	"rpc": true, "returns": true, "to": true, "repeated": true, "optional": true,
	"required": true, "stream": true, "export": true, "local": true,
	"int32": true, "int64": true, "uint32": true, "uint64": true, "sint32": true,
	"sint64": true, "fixed32": true, "fixed64": true, "sfixed32": true, "sfixed64": true,
	"float": true, "double": true, "bool": true, "string": true, "bytes": true,
	"inf": true, "nan": true, "true": true, "false": true, "null": true, "map": true,
	"max": true, "in": true, "default": true, "json_name": true,
}

// scan lexes one token at start with protocompile's rules, pushes it and
// returns its end. rawKind and rawEnd describe the easyprotoc token there.
func (t *tokenizer) scan(start uint32, rawKind lexer.Kind, rawEnd uint32) uint32 {
	src := t.src
	n := uint32(len(src))
	c := src[start]
	var next byte
	if start+1 < n {
		next = src[start+1]
	}
	switch {
	case c == '/' && next == '*':
		end := n
		if i := bytes.Index(src[start+2:], []byte("*/")); i >= 0 {
			end = start + 2 + uint32(i) + 2
		} else {
			t.errorAt(start, "unterminated block comment")
		}
		t.out.Push(lexer.KindBlockComment, start, end-start)
		return end
	case c == '*' && next == '/':
		t.errorAt(start, "unexpected `*/`")
		t.out.Push(lexer.KindError, start, 2)
		return start + 2
	case c == '&' && next == '&', c == '|' && next == '|':
		t.out.Push(lexer.KindPunct, start, 2)
		return start + 2
	case c == '.' && isDigit(next), isDigit(c):
		return t.number(start, rawKind, rawEnd)
	case c == '"', c == '\'':
		return t.str(start, start)
	case c < utf8.RuneSelf && isProtoPunct(c):
		t.out.Push(lexer.KindPunct, start, 1)
		return start + 1
	}
	r, size := utf8.DecodeRune(src[start:])
	switch {
	case unicode.Is(unicode.Pattern_White_Space, r):
		return start + uint32(size)
	case isXIDStart(r):
		return t.ident(start)
	}
	t.badBytes(start, uint32(size))
	return start + uint32(size)
}

// isProtoPunct reports the single-byte punctuation protocompile lexes as a
// keyword token rather than an unrecognized byte.
func isProtoPunct(c byte) bool {
	return bytes.IndexByte([]byte(";,.:@#$~+-*/%!?=()[]{}<>"), c) >= 0
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// badBytes appends an unrecognized byte run, merging it with an adjacent
// preceding run like protocompile's lexer.
func (t *tokenizer) badBytes(start, size uint32) {
	out := t.out
	if last := out.Len() - 1; last >= 0 && out.Kinds[last] == lexer.KindError &&
		out.Starts[last]+out.Lens[last] == start && !t.isRComment(last) {
		out.Lens[last] += size
		return
	}
	t.errorAt(start, "unrecognized token")
	out.Push(lexer.KindError, start, size)
}

func (t *tokenizer) isRComment(i int) bool {
	return t.out.Lens[i] == 2 && string(t.src[t.out.Starts[i]:t.out.Starts[i]+2]) == "*/"
}

// trailingUnrecognized reports a run of unrecognized bytes at the end of
// the token stream. protocompile only emits such a run when a later token is
// pushed (whitespace included), so a run that ends the file is dropped
// silently unless unclosed brackets push their closing tokens after it.
func (t *tokenizer) trailingUnrecognized() bool {
	out := t.out
	last := out.Len() - 1
	return last >= 0 && out.Kinds[last] == lexer.KindError && !t.isRComment(last) &&
		int(out.Starts[last]+out.Lens[last]) == len(t.src)
}

func (t *tokenizer) ident(start uint32) uint32 {
	src := t.src
	end := start
	for int(end) < len(src) {
		r, size := utf8.DecodeRune(src[end:])
		if !isXIDContinue(r) {
			break
		}
		end += uint32(size)
	}
	raw := end
	// protocompile trims trailing non-printable runes off the identifier.
	for end > start {
		r, size := utf8.DecodeLastRune(src[start:end])
		if unicode.IsPrint(r) {
			break
		}
		end -= uint32(size)
	}
	if end == start {
		t.errorAt(start, "unrecognized token")
		t.out.Push(lexer.KindError, start, raw-start)
		return raw
	}
	if int(raw) < len(src) {
		if next := src[raw]; (next == '"' || next == '\'' && isStringAffix(src[start:raw])) && !keywords[string(src[start:raw])] {
			return t.str(start, raw)
		}
	}
	if !isASCIIIdent(src[start:end]) {
		t.errorAt(start, "non-ASCII identifiers are not allowed")
	}
	t.out.Push(lexer.KindIdent, start, end-start)
	return end
}

func isASCIIIdent(b []byte) bool {
	for _, c := range b {
		if c >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// str lexes a string whose prefix starts at start and whose quote is at q.
func (t *tokenizer) str(start, q uint32) uint32 {
	src := t.src
	n := uint32(len(src))
	quote := src[q : q+1]
	if q+2 < n && src[q+1] == src[q] && src[q+2] == src[q] {
		quote = src[q : q+3]
	}
	i := q + uint32(len(quote))
	terminated := false
	var firstErr uint32
	errMsg := ""
	setErr := func(at uint32, msg string) {
		if errMsg == "" {
			firstErr, errMsg = at, msg
		}
	}
	for i < n {
		if bytes.HasPrefix(src[i:], quote) {
			i += uint32(len(quote))
			terminated = true
			break
		}
		switch src[i] {
		case 0:
			setErr(i, "unescaped NUL bytes are not permitted in string literals")
		case '\n':
			setErr(i, "unescaped newlines are not permitted in string literals")
		case '\\':
			if !validEscape(src[i+1:]) {
				setErr(i, "invalid escape sequence")
			}
			i++
			if i >= n {
				continue
			}
		}
		_, size := utf8.DecodeRune(src[i:])
		i += uint32(size)
	}
	if !terminated {
		t.errorAt(start, "unterminated string literal")
	}
	if errMsg != "" {
		t.errorAt(firstErr, errMsg)
	}
	t.out.Push(lexer.KindString, start, i-start)
	return i
}

// validEscape reports whether the bytes after a backslash form an escape
// protocompile accepts with buf's lexer options.
func validEscape(rest []byte) bool {
	if len(rest) == 0 {
		return false
	}
	hex := func(want int) bool {
		k := 0
		for k < want && k+1 < len(rest) && isHex(rest[k+1]) {
			k++
		}
		return k == want
	}
	switch rest[0] {
	case 'n', 'r', 't', '\\', '\'', '"', 'a', 'b', 'f', 'v', '?', '0', '1', '2', '3', '4', '5', '6', '7':
		return true
	case 'x', 'X':
		return len(rest) > 1 && isHex(rest[1])
	case 'u':
		return hex(4)
	case 'U':
		return hex(8)
	}
	return false
}

func isHex(c byte) bool {
	return isDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// number lexes a number like protocompile's lexRawNumber. A run that
// easyprotoc lexed as the same valid number keeps its kind.
func (t *tokenizer) number(start uint32, rawKind lexer.Kind, rawEnd uint32) uint32 {
	src := t.src
	end := start
	for int(end) < len(src) {
		c := src[end]
		if c == 'e' || c == 'E' {
			end++
			if int(end) < len(src) && (src[end] == '+' || src[end] == '-') {
				end++
			}
			continue
		}
		r, size := utf8.DecodeRune(src[end:])
		if r != '.' && r != '_' && !unicode.IsDigit(r) && !unicode.IsLetter(r) {
			break
		}
		end += uint32(size)
	}
	kind := lexer.KindInt
	if (rawKind == lexer.KindInt || rawKind == lexer.KindFloat) && rawEnd == end {
		kind = rawKind
	} else if _, ok := lexNumber(string(src[start:end])); !ok {
		t.errorAt(start+numberErrorOffset(src[start:end]), "invalid number literal")
	}
	// Otherwise Protobuf has no such literal (0b101, 0x, 1_000), but
	// protocompile's lexer accepts it; the parser reports it only where it
	// legalizes a value (legalizeLiterals).
	t.out.Push(kind, start, end-start)
	return end
}

// numberErrorOffset returns where protocompile reports a malformed number:
// the position errtoken.InvalidNumber diagnoses (an extra decimal point, a
// fractional exponent or the first invalid digit of the mantissa, then of
// the exponent), with the prefix, exponent and suffix split as the lexer's
// lexNumber does with buf's options (old-style octal, `u` suffix).
func numberErrorOffset(text []byte) uint32 {
	s := string(text)
	prefix, base := 0, byte(10)
	if len(s) >= 2 {
		switch s[:2] {
		case "0b", "0B":
			prefix, base = 2, 2
		case "0o", "0O":
			prefix, base = 2, 8
		case "0x", "0X":
			prefix, base = 2, 16
		}
	}
	digits := s[prefix:]
	if prefix == 0 && len(s) >= 2 && s[0] == '0' && treatAsOctal(s) {
		// A legacy octal keeps its leading zero among the digits.
		prefix, base = 1, 8
	}

	expIdx := -1
	if strings.ContainsAny(digits, ".EePp") {
		expIdx = strings.IndexAny(digits, "pP")
		if expIdx == -1 {
			expIdx = strings.IndexAny(digits, "eE")
		}
	}
	haystack, suffixBase := digits, base
	if expIdx != -1 {
		haystack, suffixBase = haystack[expIdx+1:], 10
	}
	suffix := ""
	if i := strings.IndexFunc(haystack, func(r rune) bool {
		return !strings.ContainsRune("_.+-", r) && !isDigitOf(r, suffixBase)
	}); i != -1 && (haystack[i:] == "u" || haystack[i:] == "U") {
		suffix = haystack[i:]
		digits = digits[:len(digits)-len(suffix)]
	}
	exp := 0
	if expIdx != -1 {
		exp = len(digits) - expIdx - len(suffix)
	}

	mantStart := prefix
	mant := s[mantStart : len(s)-len(suffix)-exp]
	if first := strings.IndexByte(mant, '.'); first != -1 {
		if second := strings.IndexByte(mant[first+1:], '.'); second != -1 {
			return uint32(mantStart + first + 1 + second)
		}
	}
	expStart, expText := 0, ""
	if exp != 0 {
		end := len(s) - len(suffix)
		expStart = end - exp + 1
		expText = s[expStart:end]
	}
	if first := strings.IndexByte(expText, '.'); first != -1 {
		if first < len(expText)-1 {
			first++
		}
		return uint32(expStart + first)
	}
	if i, ok := firstBadDigit(mant, base); ok {
		return uint32(mantStart + i)
	}
	if i, ok := firstBadDigit(expText, base); ok {
		return uint32(expStart + i)
	}
	return 0
}

// rawNumber is what protocompile's lexNumber records about a number.
type rawNumber struct {
	base byte
	// prefix is the base prefix: "0b", "0o", "0x", "0" for a legacy octal
	// or "".
	prefix string
	// suffix is a `u` suffix.
	suffix  string
	isFloat bool
	// separators reports `_` digit separators.
	separators bool
}

// lexNumber parses a raw number like protocompile's lexNumber with buf's
// options (old-style octal, `u` suffix) and reports whether it is accepted
// without errtoken.InvalidNumber: its digits after the prefix and suffix
// are an integer of that base, separators and an empty run included, or a
// decimal or hexadecimal float.
func lexNumber(s string) (rawNumber, bool) {
	n := rawNumber{base: 10}
	if len(s) >= 2 {
		switch s[:2] {
		case "0b", "0B":
			n.base = 2
		case "0o", "0O":
			n.base = 8
		case "0x", "0X":
			n.base = 16
		}
	}
	if n.base != 10 {
		n.prefix = s[:2]
	}
	digits := s[len(n.prefix):]
	legacyOctal := n.prefix == "" && len(s) >= 2 && s[0] == '0' && treatAsOctal(s)
	if legacyOctal {
		n.base, n.prefix = 8, "0"
	}
	haystack, suffixBase := digits, n.base
	if strings.ContainsAny(digits, ".EePp") {
		expIdx := strings.IndexAny(digits, "pP")
		if expIdx == -1 {
			expIdx = strings.IndexAny(digits, "eE")
		}
		if expIdx != -1 {
			haystack, suffixBase = haystack[expIdx+1:], 10
		}
	}
	if i := strings.IndexFunc(haystack, func(r rune) bool {
		return !strings.ContainsRune("_.+-", r) && !isDigitOf(r, suffixBase)
	}); i != -1 && (haystack[i:] == "u" || haystack[i:] == "U") {
		n.suffix = haystack[i:]
		digits = digits[:len(digits)-1]
	}
	n.separators = strings.Contains(digits, "_")
	if !strings.ContainsFunc(digits, func(r rune) bool { return r != '_' && !isDigitOf(r, n.base) }) {
		return n, true
	}
	if legacyOctal && !treatAsOctal(digits) {
		n.base, n.prefix = 10, ""
	}
	n.isFloat = strings.ContainsAny(digits, ".-")
	switch n.base {
	case 10:
		return n, decFloat.MatchString(digits)
	case 16:
		return n, hexFloat.MatchString(digits)
	}
	return n, false
}

// protobufBase reports whether protocompile's legalizeLiteral accepts the
// base of the number: not binary, `0o` octal or a hexadecimal float.
func (n rawNumber) protobufBase() bool {
	switch n.base {
	case 2:
		return false
	case 8:
		return n.prefix == "0"
	case 16:
		return !n.isFloat
	}
	return true
}

// decFloat and hexFloat are protocompile's fpRegexp patterns for decimal
// and hexadecimal floats with `_` digit separators.
var (
	decFloat = regexp.MustCompile(`^((?:[0-9]+|[0-9][0-9_]+[0-9])?(?:\.(?:[0-9]+|[0-9][0-9_]+[0-9])?)?)(?:([eEpP])([+-]?[0-9]+|[0-9][0-9_]+[0-9]))?$`)
	hexFloat = regexp.MustCompile(`^((?:[0-9a-fA-F]+|[0-9a-fA-F][0-9a-fA-F_]+[0-9a-fA-F])?(?:\.(?:[0-9a-fA-F]+|[0-9a-fA-F][0-9a-fA-F_]+[0-9a-fA-F])?)?)(?:([pP])([+-]?[0-9]+|[0-9][0-9_]+[0-9]))?$`)
)

// treatAsOctal is protocompile's `^[0-9a-dfA-DF_]+$`: a literal with a
// leading zero is octal unless it looks like a float.
func treatAsOctal(s string) bool {
	for _, c := range []byte(s) {
		if !isDigit(c) && (c < 'a' || c > 'd') && (c < 'A' || c > 'D') && c != 'f' && c != 'F' && c != '_' {
			return false
		}
	}
	return true
}

func firstBadDigit(digits string, base byte) (int, bool) {
	for i, r := range digits {
		if !strings.ContainsRune("_-+.", r) && !isDigitOf(r, base) {
			return i, true
		}
	}
	return 0, false
}

// isDigitOf is protocompile's unicodex.Digit: an ASCII digit or letter
// whose value is below base.
func isDigitOf(r rune, base byte) bool {
	var v rune
	switch {
	case r >= '0' && r <= '9':
		v = r - '0'
	case r >= 'a' && r <= 'z':
		v = r - 'a' + 10
	case r >= 'A' && r <= 'Z':
		v = r - 'A' + 10
	default:
		return false
	}
	return v < rune(base)
}

// isXIDStart and isXIDContinue port protocompile's internal/ext/unicodex.
func isXIDStart(r rune) bool {
	if r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
		return true
	}
	return unicode.In(r, unicode.Letter, unicode.Nl, unicode.Other_ID_Start) &&
		!unicode.In(r, unicode.Pattern_Syntax, unicode.Pattern_White_Space)
}

func isXIDContinue(r rune) bool {
	if r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
		return true
	}
	return unicode.In(r, unicode.Letter, unicode.Cf, unicode.Mn, unicode.Mc, unicode.Nl, unicode.Nd,
		unicode.Pc, unicode.Other_ID_Start) &&
		!unicode.In(r, unicode.Pattern_Syntax, unicode.Pattern_White_Space)
}

// fuseBrackets pairs ( [ { with their closers like protocompile's
// fuseBraces, including its recovery for mismatched closers. Openers left
// unclosed are closed by zero-length tokens appended at the end of the
// file, innermost first. It returns the partner of every bracket, -1 for
// other tokens and for brackets left unfused.
func fuseBrackets(src []byte, ts *lexer.TokenStream, errs *[]Error) []int32 {
	match := make([]int32, ts.Len())
	var braces []int
	for i := range ts.Len() {
		match[i] = -1
		if ts.Kinds[i] == lexer.KindPunct && ts.Lens[i] == 1 && bytes.IndexByte([]byte("()[]{}"), src[ts.Starts[i]]) >= 0 {
			braces = append(braces, i)
		}
	}
	text := func(i int) byte {
		if i < 0 {
			return 0
		}
		return src[ts.Starts[i]]
	}
	opener := func(c byte) byte {
		switch c {
		case ')':
			return '('
		case ']':
			return '['
		case '}':
			return '{'
		}
		return 0
	}
	unmatched := func(i int) {
		*errs = append(*errs, Error{offset: ts.Starts[i], Message: "encountered unmatched `" + string(text(i)) + "`"})
	}
	fuse := func(a, b int) {
		match[a], match[b] = int32(b), int32(a)
	}
	var opens []int
	for k := 0; k < len(braces); k++ {
		t2 := braces[k]
		open := opener(text(t2))
		if open == 0 {
			opens = append(opens, t2)
			continue
		}
		if len(opens) == 0 {
			unmatched(t2)
			continue
		}
		t1 := opens[len(opens)-1]
		if text(t1) == open {
			fuse(t1, t2)
			opens = opens[:len(opens)-1]
			continue
		}
		t0, t3 := -1, -1
		if len(opens) > 1 {
			t0 = opens[len(opens)-2]
		}
		if k+1 < len(braces) {
			t3 = braces[k+1]
		}
		nextOpen := opener(text(t3))
		leftMatch := t0 >= 0 && text(t0) == open
		rightMatch := text(t3) != nextOpen && nextOpen != 0 && text(t1) == nextOpen
		switch {
		case leftMatch && rightMatch:
			unmatched(t1)
			fuse(t0, t2)
			opens = opens[:len(opens)-2]
			k++
		case leftMatch:
			unmatched(t1)
			fuse(t0, t2)
			opens = opens[:len(opens)-2]
		case rightMatch:
			unmatched(t1)
			fuse(t1, t3)
			opens = opens[:len(opens)-1]
			k++
		default:
			unmatched(t2)
		}
	}
	for _, open := range opens {
		unmatched(open)
	}
	for _, open := range slices.Backward(opens) {
		ts.Push(lexer.KindError, uint32(len(src)), 0)
		match = append(match, int32(open))
		match[open] = int32(len(match) - 1)
	}
	return match
}
