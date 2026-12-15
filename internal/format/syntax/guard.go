package syntax

import (
	"fmt"
	"strings"

	"github.com/easyp-tech/easyprotoc/lexer"
)

// FirstLost is the source-loss guard of deviation 2 from buf: it returns an
// error at the first identifier, keyword, number or string of src that out
// lacks, or nil when out keeps all of them. Tokens are compared as
// protocompile sees them, so a malformed number, an unterminated string or a
// non-ASCII identifier counts; punctuation, comments, whitespace and
// unrecognized bytes do not. Occurrences are counted, the order is not:
// formatting reorders imports and options.
//
// It returns an error, never a silent pass, when src or out cannot be
// tokenized.
func FirstLost(src, out []byte) (*Error, error) {
	outTokens, err := tokenize(out)
	if err != nil {
		return nil, fmt.Errorf("tokenize: %w", err)
	}
	have := make(map[string]int)
	for i := range outTokens.out.Len() {
		for _, w := range words(out, outTokens.out, i) {
			have[w]++
		}
	}
	srcTokens, err := tokenize(src)
	if err != nil {
		return nil, fmt.Errorf("tokenize: %w", err)
	}
	ts := srcTokens.out
	if srcTokens.unparsed {
		// protocompile sees no tokens in a file that is not UTF-8 text and
		// buf prints it empty; its words are easyprotoc's.
		ts = lexer.NewTokenStream(0, 0)
		if err := lexer.Lex(src, ts); err != nil {
			return nil, fmt.Errorf("Lex: %w", err)
		}
	}
	for i := range ts.Len() {
		ws := words(src, ts, i)
		if ws == nil && srcTokens.unparsed && ts.Kinds[i] == lexer.KindError && src[ts.Starts[i]] != '/' {
			// In easyprotoc's view, malformed strings and numbers are
			// errors; everything but a comment counts.
			ws = []string{string(src[ts.Starts[i] : ts.Starts[i]+ts.Lens[i]])}
		}
		offset := ts.Starts[i]
		for _, w := range ws {
			if have[w] > 0 {
				have[w]--
				offset += uint32(len(w))
				continue
			}
			lines := lineStarts(src)
			line := lineOf(lines, offset)
			return &Error{
				Line:    line + 1,
				Column:  int(offset-lines[line]) + 1,
				Message: fmt.Sprintf("formatting would drop %q after a syntax error; fix the syntax error first", w),
				offset:  offset,
			}, nil
		}
	}
	return nil, nil
}

// words returns the words of token i: an identifier, number or string. A
// string with a prefix is its prefix and its quoted part, because buf
// prints path components tightly and `x "a"` comes out as the prefixed
// string `x"a"`.
func words(src []byte, ts *lexer.TokenStream, i int) []string {
	text := string(src[ts.Starts[i] : ts.Starts[i]+ts.Lens[i]])
	switch ts.Kinds[i] {
	case lexer.KindIdent, lexer.KindInt, lexer.KindFloat:
		return []string{text}
	case lexer.KindString:
		if quote := strings.IndexAny(text, `"'`); quote > 0 {
			return []string{text[:quote], text[quote:]}
		}
		return []string{text}
	}
	return nil
}
