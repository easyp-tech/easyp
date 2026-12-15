// Package format prints Protocol Buffers sources byte for byte like the
// pinned reference buf format (see package reference), except where buf has
// a defect EasyP fixes (deviations 6-9 in .spec/CLI.md). Tokens come from the
// easyprotoc lexer, package syntax builds the lossless tree and package
// printer prints it.
package format

import (
	"fmt"

	"github.com/easyp-tech/easyp/internal/format/printer"
	"github.com/easyp-tech/easyp/internal/format/syntax"
)

// Source formats one .proto source. Like buf, it formats sources with syntax
// errors as far as the parser recovers from them, with two exceptions that
// return a *syntax.Error: a source with a corrupt top-level definition,
// which buf rejects, reports the first syntax error (deviation 3: the
// position matches buf, the message is EasyP's own); and a source with
// syntax errors whose formatted output would lose an identifier, keyword,
// number or string reports the first lost token instead of printing it
// (deviation 2: buf silently drops such code).
func Source(src []byte) ([]byte, error) {
	return appendSource(make([]byte, 0, len(src)), src)
}

// appendSource is Source appending the formatted source to dst.
func appendSource(dst, src []byte) ([]byte, error) {
	f, err := syntax.Parse(src)
	if err != nil {
		return nil, fmt.Errorf("Parse: %w", err)
	}
	if f.Corrupt() {
		first := f.Errors()[0]
		return nil, &first
	}
	out := printer.Print(dst, f)
	if len(f.Errors()) == 0 {
		return out, nil
	}
	lost, err := syntax.FirstLost(src, out[len(dst):])
	if err != nil {
		return nil, fmt.Errorf("FirstLost: %w", err)
	}
	if lost != nil {
		return nil, lost
	}
	return out, nil
}
