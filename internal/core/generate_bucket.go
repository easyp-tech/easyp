package core

import (
	"context"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/easyp-tech/easyp/internal/parallel"
)

// ImmutableData represents an immutable byte slice.
type ImmutableData struct {
	data []byte
}

func newImmutableData(data []byte) *ImmutableData {
	return &ImmutableData{data: data}
}

func (i *ImmutableData) Data() []byte {
	return i.data
}

// GenerateBucket is a thread-safe in-memory bucket for storing generated files.
// It provides methods for adding, retrieving, and removing files.
type GenerateBucket struct {
	filesToWrite map[string]*ImmutableData
	fileRoots    map[string]string
	outputPaths  map[string][]string
	lock         sync.RWMutex
}

func NewGenerateBucket() *GenerateBucket {
	return &GenerateBucket{
		filesToWrite: make(map[string]*ImmutableData),
		fileRoots:    make(map[string]string),
		outputPaths:  make(map[string][]string),
	}
}

func (b *GenerateBucket) PutFile(_ context.Context, path string, data []byte) {
	b.lock.Lock()
	defer b.lock.Unlock()

	b.filesToWrite[path] = newImmutableData(data)
}

// PutFileInRoot stages a file anchored beneath rootDir so DumpToFs confines
// directory creation and file writes through os.OpenRoot(rootDir).
func (b *GenerateBucket) PutFileInRoot(_ context.Context, rootDir, relPath string, data []byte) {
	fullPath := filepath.Join(rootDir, relPath)
	b.lock.Lock()
	defer b.lock.Unlock()

	b.filesToWrite[fullPath] = newImmutableData(data)
	b.fileRoots[fullPath] = rootDir
}

func (b *GenerateBucket) setFileRoot(path, rootDir string) {
	if rootDir == "" {
		return
	}
	b.lock.Lock()
	defer b.lock.Unlock()

	b.fileRoots[path] = rootDir
}

func (b *GenerateBucket) GetFile(_ context.Context, path string) (*ImmutableData, bool) {
	b.lock.RLock()
	defer b.lock.RUnlock()
	file, ok := b.filesToWrite[path]
	return file, ok
}

// recordOutputPath retains response filenames in their output directory across
// plugins and plans. Several producers may share a filename but relocate it to
// distinct packages, so that filename becomes ambiguous for later insertions.
func (b *GenerateBucket) recordOutputPath(originalPath, outputPath string) {
	b.lock.Lock()
	defer b.lock.Unlock()

	if !slices.Contains(b.outputPaths[originalPath], outputPath) {
		b.outputPaths[originalPath] = append(b.outputPaths[originalPath], outputPath)
	}
}

func (b *GenerateBucket) insertionOutputPath(originalPath string) (string, error) {
	b.lock.RLock()
	defer b.lock.RUnlock()

	paths := b.outputPaths[originalPath]
	switch len(paths) {
	case 0:
		return originalPath, nil
	case 1:
		return paths[0], nil
	default:
		return "", fmt.Errorf("ambiguous insertion target %q maps to multiple generated output paths %q", originalPath, paths)
	}
}

func (b *GenerateBucket) DumpToFs(ctx context.Context) error {
	b.lock.Lock()
	defer b.lock.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	paths := slices.Sorted(maps.Keys(b.filesToWrite))

	// Validate the complete generated Go layout before writing any file.
	packages := make(map[string]string)
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		file := b.filesToWrite[path]
		if !strings.HasSuffix(path, ".go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), path, file.Data(), parser.PackageClauseOnly)
		if err != nil {
			return fmt.Errorf("invalid generated Go package in %s: %w", path, err)
		}
		key := filepath.Dir(path)
		if strings.HasSuffix(path, "_test.go") && strings.HasSuffix(parsed.Name.Name, "_test") {
			continue
		}
		if previous, ok := packages[key]; ok && previous != parsed.Name.Name {
			return fmt.Errorf("conflicting Go packages %q and %q in %s; use distinct out directories and matching go_package import paths", previous, parsed.Name.Name, key)
		}
		packages[key] = parsed.Name.Name
	}
	// Open each distinct output root once via os.OpenRoot so all anchored writes
	// are kernel-confined beneath their configured output directory.
	openedRoots := make(map[string]*os.Root)
	defer func() {
		for _, root := range openedRoots {
			_ = root.Close()
		}
	}()
	for _, path := range paths {
		rootDir := b.fileRoots[path]
		if rootDir == "" {
			continue
		}
		if _, ok := openedRoots[rootDir]; ok {
			continue
		}
		if err := os.MkdirAll(rootDir, 0o755); err != nil {
			return fmt.Errorf("os.MkdirAll %s: %w", rootDir, err)
		}
		root, err := os.OpenRoot(rootDir)
		if err != nil {
			return fmt.Errorf("os.OpenRoot %s: %w", rootDir, err)
		}
		openedRoots[rootDir] = root
	}

	// Write on bounded workers; errors are reported in path order, so the
	// failure is as deterministic as a serial write, though files after it may
	// already be written.
	return parallel.Run(ctx, len(paths), maxWriteWorkers, func(index int) error {
		path := paths[index]
		data := b.filesToWrite[path].Data()
		if rootDir := b.fileRoots[path]; rootDir != "" {
			relPath, err := filepath.Rel(rootDir, path)
			if err != nil {
				return fmt.Errorf("filepath.Rel %s: %w", path, err)
			}
			return writeFileInRoot(openedRoots[rootDir], rootDir, relPath, data)
		}

		dir := filepath.Dir(path)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("os.MkdirAll %s: %w", dir, err)
		}

		if info, err := os.Lstat(path); err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("refusing to write generated file through symlink %s", path)
			}
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("os.Lstat %s: %w", path, err)
		}

		f, err := os.Create(path)
		if err != nil {
			return fmt.Errorf("os.Create %s: %w", path, err)
		}

		_, err = f.Write(data)
		if err != nil {
			return errors.Join(fmt.Errorf("f.Write %s: %w", path, err), f.Close())
		}

		if err := f.Close(); err != nil {
			return fmt.Errorf("f.Close %s: %w", path, err)
		}
		return nil
	})
}

func writeFileInRoot(root *os.Root, rootDir, relPath string, data []byte) error {
	if !filepath.IsLocal(relPath) {
		return fmt.Errorf("refusing to write generated file outside root %s: %s", rootDir, relPath)
	}
	relDir := filepath.Dir(relPath)
	if relDir != "." {
		if err := rejectSymlinkAncestors(root, rootDir, relDir); err != nil {
			return err
		}
		if err := root.MkdirAll(relDir, 0o755); err != nil {
			return fmt.Errorf("os.MkdirAll %s: %w", filepath.Join(rootDir, relDir), err)
		}
		if err := rejectSymlinkAncestors(root, rootDir, relDir); err != nil {
			return err
		}
	}

	if info, err := root.Lstat(relPath); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to write generated file through symlink %s", filepath.Join(rootDir, relPath))
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("os.Lstat %s: %w", filepath.Join(rootDir, relPath), err)
	}

	f, err := root.Create(relPath)
	if err != nil {
		return fmt.Errorf("os.Create %s: %w", filepath.Join(rootDir, relPath), err)
	}

	_, err = f.Write(data)
	if err != nil {
		return errors.Join(fmt.Errorf("f.Write %s: %w", filepath.Join(rootDir, relPath), err), f.Close())
	}

	if err := f.Close(); err != nil {
		return fmt.Errorf("f.Close %s: %w", filepath.Join(rootDir, relPath), err)
	}
	return nil
}

func rejectSymlinkAncestors(root *os.Root, rootDir, relDir string) error {
	current := ""
	for _, component := range strings.Split(relDir, string(filepath.Separator)) {
		if component == "" || component == "." {
			continue
		}
		current = filepath.Join(current, component)
		info, err := root.Lstat(current)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("os.Lstat %s: %w", filepath.Join(rootDir, current), err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to write generated file through symlink %s", filepath.Join(rootDir, current))
		}
	}
	return nil
}

// maxWriteWorkers bounds concurrent generated-file writes.
const maxWriteWorkers = 8
