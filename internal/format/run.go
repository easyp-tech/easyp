package format

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/easyp-tech/easyp/internal/format/syntax"
)

// Options configures Run.
type Options struct {
	// Root is the directory relative paths are resolved against, normally the
	// working directory.
	Root string
	// Path is an explicit .proto file or directory. Empty selects Root and
	// skips easyp_vendor, node_modules, hidden directories and nested Git
	// repositories (deviation 1 from buf) unless Paths names them; an
	// explicit path is formatted exactly as buf would, without skipping.
	Path string
	// Paths limits a directory input to these files or directories.
	Paths []string
	// ExcludePaths removes these files or directories from a directory input.
	ExcludePaths []string
	// DisableSymlinks stops following symlinks while selecting files and
	// refuses to write any file through a symlink (deviation 10).
	DisableSymlinks bool
	// Diff prints a unified diff of every changed file to Stdout like buf
	// format -d, using the system diff. Alone it prints nothing else; with
	// Write or a non-stdout Output those results are written as well.
	Diff bool
	// Write rewrites changed files in place.
	Write bool
	// Output is "" or "-" for Stdout, a path with the .proto extension for a
	// single file receiving every formatted file, or a directory receiving
	// each formatted file at its path relative to the input.
	Output string
	// ExitCode makes Run return ErrUnformatted after writing its results if
	// any selected file was not already formatted.
	ExitCode bool
	// StdinFilepath, when set, formats a single file read from Stdin and
	// prints it to Stdout; the path is only used in messages.
	StdinFilepath string
	// Stdin is the source read with StdinFilepath.
	Stdin io.Reader
	// Stdout receives the formatted files concatenated in path order.
	Stdout io.Writer
}

// ErrUnformatted reports, with Options.ExitCode, that some selected file was
// not already formatted. The results are written before it is returned.
var ErrUnformatted = errors.New("files are not formatted")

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

func (f *file) changed() bool {
	return !bytes.Equal(f.src, f.formatted)
}

// Run formats the selected files and writes them where Options says. Nothing
// is written unless every file formats: a file with syntax errors that buf
// rejects, or whose formatting would lose source (see Source), fails the run
// with a *Failure at its first error in path order. A cancelled ctx stops
// the run and returns its error, also in place of any other error. Writes are
// not transactional: ctx is checked before each file is written, and files
// written before the cancellation stay.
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
	if opts.StdinFilepath != "" {
		return runStdin(ctx, opts)
	}
	if opts.Write && !isStdout(opts.Output) {
		return failuref("cannot use --output when using --write")
	}
	selected, err := selectFiles(opts)
	if err != nil {
		return fmt.Errorf("selectFiles: %w", err)
	}
	if opts.DisableSymlinks {
		if err := refuseSymlinkedTargets(opts, selected); err != nil {
			return err
		}
	}
	files, err := formatFiles(ctx, selected)
	if err != nil {
		return fmt.Errorf("formatFiles: %w", err)
	}
	changed := slices.ContainsFunc(files, func(f file) bool { return f.changed() })

	if opts.Diff {
		for i := range files {
			if err := writeDiff(ctx, opts.Stdout, &files[i]); err != nil {
				return fmt.Errorf("writeDiff: %w", err)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("Err: %w", err)
	}
	switch {
	case opts.Diff && !opts.Write && isStdout(opts.Output):
		// Like buf, -d alone prints only the diff.
	case opts.Write:
		for _, f := range files {
			if !f.changed() {
				continue
			}
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("Err: %w", err)
			}
			if err := writeFile(f.path, f.formatted); err != nil {
				return fmt.Errorf("writeFile: %w", err)
			}
		}
	case isStdout(opts.Output):
		if _, err := opts.Stdout.Write(joinFormatted(files)); err != nil {
			return fmt.Errorf("Write: %w", err)
		}
	case filepath.Ext(opts.Output) == ".proto":
		if err := writeFile(resolve(opts.Root, opts.Output), joinFormatted(files)); err != nil {
			return fmt.Errorf("writeFile: %w", err)
		}
	default:
		if err := writeDir(ctx, opts.Root, opts.Output, files); err != nil {
			return fmt.Errorf("writeDir: %w", err)
		}
	}
	if opts.ExitCode && changed {
		return ErrUnformatted
	}
	return nil
}

// formatFiles reads and formats the selected files in parallel, one worker
// per CPU, each printing into a buffer it reuses: an already formatted file
// costs no copy, a changed one a single copy of exactly its size. The files
// keep their order. When files fail, the error of the first one in that
// order is returned, as a sequential run would.
func formatFiles(ctx context.Context, selected []selected) ([]file, error) {
	files := make([]file, len(selected))
	errs := make([]error, len(selected))
	var next atomic.Int64
	// failed is the lowest index of a file that failed; later files are
	// not formatted any more.
	var failed atomic.Int64
	failed.Store(int64(len(selected)))
	var wg sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), len(selected)) {
		wg.Go(func() {
			var buf []byte
			for ctx.Err() == nil {
				i := next.Add(1) - 1
				if i >= failed.Load() {
					return
				}
				files[i].selected = selected[i]
				buf, errs[i] = formatFile(&files[i], buf[:0])
				for errs[i] != nil {
					lowest := failed.Load()
					if i >= lowest || failed.CompareAndSwap(lowest, i) {
						break
					}
				}
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("Err: %w", err)
	}
	for _, err := range errs {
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

func runStdin(ctx context.Context, opts Options) error {
	switch {
	case opts.Path != "":
		return failuref("cannot specify an input when using --stdin-filepath")
	case opts.Write:
		return failuref("cannot use --write when using --stdin-filepath")
	case !isStdout(opts.Output):
		return failuref("cannot use --output when using --stdin-filepath")
	case len(opts.Paths) > 0:
		return failuref("cannot use --path when using --stdin-filepath")
	case len(opts.ExcludePaths) > 0:
		return failuref("cannot use --exclude-path when using --stdin-filepath")
	}
	if path.Ext(filepath.ToSlash(opts.StdinFilepath)) != ".proto" {
		return failuref("--stdin-filepath must be a path to a .proto file")
	}
	src, err := readAll(ctx, opts.Stdin)
	if err != nil {
		return fmt.Errorf("readAll: %w", err)
	}
	formatted, err := Source(src)
	if err != nil {
		return sourceFailure(opts.StdinFilepath, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	f := file{selected: selected{display: opts.StdinFilepath}, src: src, formatted: formatted}
	if opts.Diff {
		if err := writeDiff(ctx, opts.Stdout, &f); err != nil {
			return fmt.Errorf("writeDiff: %w", err)
		}
	} else if _, err := opts.Stdout.Write(formatted); err != nil {
		return fmt.Errorf("Write: %w", err)
	}
	if opts.ExitCode && f.changed() {
		return ErrUnformatted
	}
	return nil
}

// readAll reads r to the end unless ctx is done first. An interrupted read
// is abandoned: its goroutine stays blocked until r returns, which for stdin
// is until the process exits.
func readAll(ctx context.Context, r io.Reader) ([]byte, error) {
	type result struct {
		data []byte
		err  error
	}
	done := make(chan result, 1)
	go func() {
		data, err := io.ReadAll(r)
		done <- result{data: data, err: err}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-done:
		if res.err != nil {
			return nil, fmt.Errorf("ReadAll: %w", res.err)
		}
		return res.data, nil
	}
}

// writeDiff prints the diff of one file, nothing when it is unchanged.
func writeDiff(ctx context.Context, w io.Writer, f *file) error {
	if !f.changed() {
		return nil
	}
	diff, err := unifiedDiff(ctx, f.src, f.formatted, f.display)
	if err != nil {
		return fmt.Errorf("unifiedDiff: %s: %w", f.display, err)
	}
	if _, err := w.Write(diff); err != nil {
		return fmt.Errorf("Write: %w", err)
	}
	return nil
}

func isStdout(output string) bool {
	return output == "" || output == "-"
}

func resolve(root, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(root, p)
}

// refuseSymlinkedTargets fails, before anything is written, when a file the
// run would write is a symlink or lies below one (deviation 10). The
// directories checked are those of symlinkedDir.
func refuseSymlinkedTargets(opts Options, files []selected) error {
	type target struct{ path, display string }
	var targets []target
	switch {
	case opts.Diff && !opts.Write && isStdout(opts.Output):
	case opts.Write:
		for _, f := range files {
			targets = append(targets, target{path: f.path, display: f.display})
		}
	case isStdout(opts.Output):
	case filepath.Ext(opts.Output) == ".proto":
		targets = append(targets, target{path: resolve(opts.Root, opts.Output), display: opts.Output})
	default:
		dir := resolve(opts.Root, opts.Output)
		for _, f := range files {
			rel := filepath.FromSlash(f.rel)
			targets = append(targets, target{path: filepath.Join(dir, rel), display: filepath.Join(opts.Output, rel)})
		}
	}
	root := filepath.Clean(opts.Root)
	for _, t := range targets {
		info, err := os.Lstat(t.path)
		if (err == nil && info.Mode()&fs.ModeSymlink != 0) || symlinkedDir(root, filepath.Dir(t.path)) {
			return failuref(`cannot write "%s" through a symlink with --disable-symlinks`, t.display)
		}
	}
	return nil
}

// writeFile replaces the content of path like buf: existing files keep their
// permissions, new files get 0644.
func writeFile(path string, content []byte) (err error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("OpenFile: %w", err)
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("Close: %w", closeErr)
		}
	}()
	if _, err := file.Write(content); err != nil {
		return fmt.Errorf("Write: %w", err)
	}
	return nil
}

// writeDir writes every formatted file below the output directory at its path
// relative to the input, creating the directory like buf.
func writeDir(ctx context.Context, root, output string, files []file) error {
	dir := resolve(root, output)
	info, err := os.Stat(dir)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return fmt.Errorf("Stat: %w", err)
	case !info.IsDir():
		return failuref("%s: not a directory", output)
	}
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("Err: %w", err)
		}
		target := filepath.Join(dir, filepath.FromSlash(f.rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return fmt.Errorf("MkdirAll: %w", err)
		}
		if err := writeFile(target, f.formatted); err != nil {
			return fmt.Errorf("writeFile: %w", err)
		}
	}
	return nil
}
