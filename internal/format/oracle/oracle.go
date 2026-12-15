// Package oracle runs the protocompile parser and printer at the commit the
// reference buf is built with, the same way buf format does, and exposes what
// easyp format is compared with: token boundaries, the "top-level
// declaration is corrupt" decision, error positions and the formatted output.
//
// The package lives in its own Go module so protocompile never enters EasyP's
// build list; only tests and fuzzing use it.
package oracle

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"

	"github.com/bufbuild/protocompile/experimental/ast/printer"
	"github.com/bufbuild/protocompile/experimental/parser"
	"github.com/bufbuild/protocompile/experimental/report"
	"github.com/bufbuild/protocompile/experimental/seq"
	"github.com/bufbuild/protocompile/experimental/source"
	"github.com/bufbuild/protocompile/experimental/source/length"
	"github.com/bufbuild/protocompile/experimental/token"
)

// Span is a byte range [Start, End) of the source.
type Span struct {
	Start, End int
}

// Diagnostic is an error-level diagnostic at a 1-based line and byte column,
// as buf format prints it.
type Diagnostic struct {
	Line, Column int
	Message      string
}

// Result is what protocompile makes of one source.
type Result struct {
	// Tokens are the spans of the natural non-whitespace tokens, comments
	// included, in source order.
	Tokens []Span
	// Corrupt reports whether some top-level definition is corrupt, which
	// makes buf format fail and print Errors.
	Corrupt bool
	// Errors are the error-level diagnostics sorted like buf prints them: by
	// position, then message; duplicates removed.
	Errors []Diagnostic
	// Output is what buf format prints when the file is not corrupt.
	Output string
	// Panic is the message of a panic protocompile recovered from. The
	// parse stops at the panic, so the rest of the result is no reference.
	Panic string
}

var bom = []byte("\xEF\xBB\xBF")

// Parse parses src like buf format does.
func Parse(path string, src []byte) (Result, error) {
	r := &report.Report{Options: report.Options{SuppressWarnings: true}}
	file, _ := parser.Parse(path, source.NewFile(path, string(src)), r)

	var res Result
	for tok := range file.Stream().All() {
		if tok.IsSynthetic() || tok.Kind() == token.Space {
			continue
		}
		span := tok.LeafSpan()
		if span.Start == span.End || span.Start == 0 && bytes.HasPrefix(src, bom) && span.End == len(bom) {
			// The zero-length tokens closing unclosed brackets at EOF and
			// a leading byte order mark are not source tokens.
			continue
		}
		res.Tokens = append(res.Tokens, Span{Start: span.Start, End: span.End})
	}
	slices.SortFunc(res.Tokens, func(a, b Span) int { return cmp.Compare(a.Start, b.Start) })

	for _, d := range r.Diagnostics {
		if d.Level() == report.ICE {
			res.Panic = d.Message()
			continue
		}
		primary := d.Primary()
		if d.Level() < report.Error || primary.IsZero() {
			continue
		}
		loc := primary.Location(primary.Start, length.Bytes)
		res.Errors = append(res.Errors, Diagnostic{Line: loc.Line, Column: loc.Column, Message: d.Message()})
	}
	slices.SortFunc(res.Errors, func(a, b Diagnostic) int {
		return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column), cmp.Compare(a.Message, b.Message))
	})
	res.Errors = slices.Compact(res.Errors)

	for decl := range seq.Values(file.Decls()) {
		if def := decl.AsDef(); !def.IsZero() && def.IsCorrupt() {
			res.Corrupt = true
		}
	}
	if res.Corrupt {
		return res, nil
	}
	out, err := printer.PrintFile(printer.Options{Format: true, Formatting: printer.Legacy()}, file)
	if err != nil {
		return res, fmt.Errorf("PrintFile: %w", err)
	}
	res.Output = out
	return res, nil
}
