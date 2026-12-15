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

// Source formats one .proto source. A source with syntax errors is not
// formatted: Source returns its first error as a *syntax.Error.
func Source(src []byte) ([]byte, error) {
	return appendSource(make([]byte, 0, len(src)), src)
}

// appendSource is Source appending the formatted source to dst.
func appendSource(dst, src []byte) ([]byte, error) {
	f, err := syntax.Parse(src)
	if err != nil {
		return nil, fmt.Errorf("Parse: %w", err)
	}
	if errs := f.Errors(); len(errs) > 0 {
		first := errs[0]
		return nil, &first
	}
	return printer.Print(dst, f), nil
}
