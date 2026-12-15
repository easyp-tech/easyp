package format

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/easyp-tech/easyp/internal/workspace"
)

type selected struct {
	// path is the file to read.
	path string
	// display is the path shown in messages: the input as given joined
	// with rel.
	display string
	// rel is the slash-separated path relative to the input directory. It
	// orders files like buf (byte-wise).
	rel string
}

func selectFiles(opts Options) ([]selected, error) {
	input := opts.Path
	if input == "" {
		input = "."
	}
	abs := resolve(opts.Root, input)
	if filepath.Ext(input) == ".proto" {
		return selectProtoFile(input, abs)
	}

	w := walker{root: abs}
	if opts.Path == "" {
		w.skipDir = func(walkPath string) bool {
			return workspace.SkipDirectory(abs, walkPath)
		}
	}
	var files []selected
	err := w.walk(func(walkPath string) error {
		rel, err := filepath.Rel(abs, walkPath)
		if err != nil {
			return fmt.Errorf("Rel: %w", err)
		}
		display := rel
		if opts.Path != "" {
			display = filepath.Join(opts.Path, rel)
		}
		files = append(files, selected{path: walkPath, display: display, rel: filepath.ToSlash(rel)})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk: %w", err)
	}
	if len(files) == 0 {
		return nil, failuref(`Module "path: "%s"" had no .proto files`, modulePath(input))
	}
	slices.SortFunc(files, func(a, b selected) int {
		return strings.Compare(a.rel, b.rel)
	})
	return files, nil
}

// selectProtoFile selects a single .proto file input. A missing file selects
// nothing, as in buf.
func selectProtoFile(input, abs string) ([]selected, error) {
	info, err := os.Stat(abs)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("Stat: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, nil
	}
	return []selected{{path: abs, display: input, rel: filepath.Base(abs)}}, nil
}

// modulePath is buf's name for a directory input in "had no .proto files":
// the cleaned relative input, or "." for absolute inputs and inputs outside
// the working directory.
func modulePath(input string) string {
	if filepath.IsAbs(input) {
		return "."
	}
	cleaned := filepath.Clean(input)
	if !isLocal(cleaned) {
		return "."
	}
	return filepath.ToSlash(cleaned)
}

func isLocal(rel string) bool {
	return rel == "." || filepath.IsLocal(rel)
}

// walker visits .proto files below root in buf's order: directories are
// read in sorted order. Symlinks below the root are not followed.
type walker struct {
	root string
	// skipDir, when set, reports whether the directory reached at walkPath
	// is left out (deviation 1). Files are never skipped: buf formats
	// hidden files too.
	skipDir func(walkPath string) bool
}

func (w *walker) walk(visit func(walkPath string) error) error {
	info, err := os.Stat(w.root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("Stat: %w", err)
	}
	return w.visit(w.root, info, visit)
}

func (w *walker) visit(walkPath string, info fs.FileInfo, visit func(string) error) error {
	if !info.IsDir() {
		if !info.Mode().IsRegular() || filepath.Ext(walkPath) != ".proto" {
			return nil
		}
		return visit(walkPath)
	}
	if walkPath != w.root && w.skipDir != nil && w.skipDir(walkPath) {
		return nil
	}
	dir, err := os.Open(walkPath)
	if err != nil {
		return fmt.Errorf("Open: %w", err)
	}
	names, err := dir.Readdirnames(-1)
	closeErr := dir.Close()
	if err != nil {
		return fmt.Errorf("Readdirnames: %w", err)
	}
	if closeErr != nil {
		return fmt.Errorf("Close: %w", closeErr)
	}
	slices.Sort(names)
	for _, name := range names {
		subWalk := filepath.Join(walkPath, name)
		subInfo, err := os.Lstat(subWalk)
		if err != nil {
			return fmt.Errorf("Lstat: %w", err)
		}
		if err := w.visit(subWalk, subInfo, visit); err != nil {
			return err
		}
	}
	return nil
}
