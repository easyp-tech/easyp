package format

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/easyp-tech/easyp/internal/format/syntax"
)

// Options configures Run.
type Options struct {
	// Root is the directory relative paths are resolved against, normally the
	// working directory.
	Root string
	// Path is an explicit .proto file or directory. Empty selects Root and
	// skips easyp_vendor, node_modules, hidden directories and nested Git
	// repositories (deviation 1 from buf); an explicit path is formatted
	// exactly as buf would, without skipping.
	Path string
	// Stdout receives the formatted files concatenated in path order.
	Stdout io.Writer
}

// Failure is an error whose message buf prints as "Failure: <message>".
type Failure struct {
	Message string
}

// Error implements error.
func (f *Failure) Error() string {
	return f.Message
}

func failuref(format string, args ...any) error {
	return &Failure{Message: fmt.Sprintf(format, args...)}
}

// sourceFailure reports a file that cannot be formatted like buf reports a
// file it rejects: "<path>:<line>:<column>:<message>". Any other error of
// Source is wrapped with the path.
func sourceFailure(path string, err error) error {
	var synErr *syntax.Error
	if errors.As(err, &synErr) {
		return failuref("%s:%d:%d:%s", path, synErr.Line, synErr.Column, synErr.Message)
	}
	return fmt.Errorf("Source: %s: %w", path, err)
}

// file is a selected file and what formatting made of it.
type file struct {
	selected
	src []byte
	// formatted is src itself when the file was already formatted.
	formatted []byte
}

// Run formats the selected files and prints them to Options.Stdout. Nothing
// is printed unless every file formats: a file with syntax errors that buf
// rejects, or whose formatting would lose source (see Source), fails the run
// with a *Failure at its first error in path order. A cancelled ctx
// stops the run and returns its error, also in place of any other error.
func Run(ctx context.Context, opts Options) error {
	err := run(ctx, opts)
	if err == nil {
		return nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("Err: %w", ctxErr)
	}
	return err
}

func run(ctx context.Context, opts Options) error {
	selected, err := selectFiles(opts)
	if err != nil {
		return fmt.Errorf("selectFiles: %w", err)
	}
	files, err := formatFiles(ctx, selected)
	if err != nil {
		return fmt.Errorf("formatFiles: %w", err)
	}
	if _, err := opts.Stdout.Write(joinFormatted(files)); err != nil {
		return fmt.Errorf("Write: %w", err)
	}
	return nil
}

// formatFiles reads and formats the selected files in order, printing into
// a buffer it reuses: an already formatted file costs no copy, a changed one
// a single copy of exactly its size. The first file that fails stops it.
func formatFiles(ctx context.Context, selected []selected) ([]file, error) {
	files := make([]file, len(selected))
	var buf []byte
	for i := range selected {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("Err: %w", err)
		}
		files[i].selected = selected[i]
		var err error
		buf, err = formatFile(&files[i], buf[:0])
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

// formatFile reads and formats f, printing into buf, and returns buf for
// reuse.
func formatFile(f *file, buf []byte) ([]byte, error) {
	src, err := os.ReadFile(f.path)
	if err != nil {
		return buf, fmt.Errorf("ReadFile: %w", err)
	}
	out, err := appendSource(buf, src)
	if err != nil {
		return buf, sourceFailure(f.display, err)
	}
	f.src, f.formatted = src, src
	if !bytes.Equal(out, src) {
		f.formatted = bytes.Clone(out)
	}
	return out, nil
}

// joinFormatted concatenates the formatted files in order.
func joinFormatted(files []file) []byte {
	size := 0
	for _, f := range files {
		size += len(f.formatted)
	}
	out := make([]byte, 0, size)
	for _, f := range files {
		out = append(out, f.formatted...)
	}
	return out
}

func resolve(root, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(root, p)
}
