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
	// path is the file to read and rewrite, reached through symlinks as
	// walked.
	path string
	// display is the path shown in messages: the input as given joined
	// with rel.
	display string
	// rel is the slash-separated path relative to the input directory. It
	// orders files like buf (byte-wise) and places them below -o <dir>.
	rel string
}

func selectFiles(opts Options) ([]selected, error) {
	input := opts.Path
	if input == "" {
		input = "."
	}
	abs := resolve(opts.Root, input)
	isFile := filepath.Ext(input) == ".proto"
	if opts.DisableSymlinks {
		// Without symlinks a directory reached through a symlink holds no
		// files (deviation 10: buf refuses only a symlinked direct parent
		// of a .proto file input).
		dir, dirInput := abs, input
		if isFile {
			dir, dirInput = filepath.Dir(abs), filepath.Dir(input)
		}
		if symlinkedDir(filepath.Clean(opts.Root), dir) {
			return nil, failuref(`Module "path: "%s"" had no .proto files`, modulePath(dirInput))
		}
	}
	if isFile {
		return selectProtoFile(opts, input, abs)
	}

	targets := resolveAll(opts.Root, opts.Paths)
	excludes := resolveAll(opts.Root, opts.ExcludePaths)
	if err := validateTargeting(opts.Root, abs, targets, excludes); err != nil {
		return nil, err
	}
	var inside []string
	for _, target := range targets {
		if containsPath(abs, target) {
			inside = append(inside, target)
		}
	}
	if len(targets) > 0 && len(inside) == 0 {
		return nil, failuref("no .proto files were targeted. This can occur if no .proto files are found in your input, " +
			"--path points to files that do not exist, or --exclude-path excludes all files.")
	}

	w := walker{
		root:     abs,
		symlinks: !opts.DisableSymlinks,
		seen:     map[string]struct{}{},
	}
	if opts.Path == "" {
		explicit := func(walkPath string) bool {
			return slices.ContainsFunc(inside, func(target string) bool {
				return containsPath(walkPath, target) || containsPath(target, walkPath)
			})
		}
		w.skipDir = func(walkPath string) bool {
			return !explicit(walkPath) && workspace.SkipDirectory(abs, walkPath)
		}
		w.skipTarget = func(walkPath, dir string) bool {
			return !explicit(walkPath) && workspace.SkipDirectory("", dir)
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
	files = slices.DeleteFunc(files, func(file selected) bool {
		if len(inside) > 0 && !slices.ContainsFunc(inside, func(target string) bool {
			return containsPath(target, file.path)
		}) {
			return true
		}
		return slices.ContainsFunc(excludes, func(exclude string) bool {
			return containsPath(exclude, file.path)
		})
	})
	slices.SortFunc(files, func(a, b selected) int {
		return strings.Compare(a.rel, b.rel)
	})
	return files, nil
}

// selectProtoFile selects a single .proto file input. A missing file selects
// nothing, as in buf.
func selectProtoFile(opts Options, input, abs string) ([]selected, error) {
	if len(opts.Paths) > 0 {
		return nil, failuref("--path is not valid for use with .proto file references")
	}
	if len(opts.ExcludePaths) > 0 {
		return nil, failuref("--exclude-path is not valid for use with .proto file references")
	}
	info, err := os.Lstat(abs)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("Lstat: %w", err)
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		if opts.DisableSymlinks {
			return nil, nil
		}
		info, err = os.Stat(abs)
		if err != nil {
			return nil, fmt.Errorf("Stat: %w", err)
		}
	}
	if !info.Mode().IsRegular() {
		return nil, nil
	}
	return []selected{{path: abs, display: input, rel: filepath.Base(abs)}}, nil
}

// symlinkedDir reports whether dir, or a directory on the way to it, is a
// symlink. For a dir inside root these are the directories below root; for
// one outside root, every directory of its absolute path from the filesystem
// root (deviation 10).
func symlinkedDir(root, dir string) bool {
	inside := containsPath(root, dir)
	for !inside || dir != root {
		info, err := os.Lstat(dir)
		if err == nil && info.Mode()&fs.ModeSymlink != 0 {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
	return false
}

// validateTargeting rejects --path and --exclude-path combinations like buf.
func validateTargeting(root, input string, targets, excludes []string) error {
	for _, target := range targets {
		if target == input {
			return failuref("given input is equal to a value of --path, this has no effect and is disallowed")
		}
		for _, exclude := range excludes {
			if target == exclude {
				return failuref(`cannot set the same path for both --path and --exclude-path: "%s"`, shown(root, target))
			}
			if containsPath(exclude, target) {
				return failuref(`excluded path "%s" contains targeted path "%s", which means all paths in "%s" will be excluded`,
					shown(root, exclude), shown(root, target), shown(root, target))
			}
		}
	}
	for _, exclude := range excludes {
		if exclude == input {
			return failuref(`given input "%s" is equal to a value of --exclude-path "%s", this would exclude everything`,
				shown(root, input), shown(root, exclude))
		}
	}
	return nil
}

func resolveAll(root string, paths []string) []string {
	resolved := make([]string, len(paths))
	for i, p := range paths {
		resolved[i] = resolve(root, p)
	}
	return resolved
}

// shown prints an absolute path relative to root when it lies inside it.
func shown(root, p string) string {
	if rel, err := filepath.Rel(root, p); err == nil && isLocal(rel) {
		return rel
	}
	return p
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

// containsPath reports whether p equals dir or lies below it. Both are clean
// absolute paths.
func containsPath(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && isLocal(rel)
}

// walker visits .proto files below root in buf's order and with buf's
// symlink handling (xfilepath.Walk in buf.build/go/standard): directories are
// read in sorted order; with symlinks, a link is followed unless its target
// was already visited, while real paths are always visited.
type walker struct {
	root     string
	symlinks bool
	// skipDir, when set, reports whether the directory reached at walkPath
	// is left out (deviation 1). Files are never skipped: buf formats
	// hidden files too.
	skipDir func(walkPath string) bool
	// skipTarget, when set, reports whether a symlink reached at walkPath
	// is left out because its target lies in or is the directory dir
	// (deviation 1 applied to where the link points).
	skipTarget func(walkPath, dir string) bool
	// resolvedRoot is root with symlinks resolved, set by walk.
	resolvedRoot string
	// seen holds resolved paths already visited.
	seen map[string]struct{}
}

func (w *walker) walk(visit func(walkPath string) error) error {
	info, err := os.Lstat(w.root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("Lstat: %w", err)
	}
	resolved := w.root
	if w.symlinks {
		// Resolve the root once so that resolved paths below it compare
		// equal to filepath.EvalSymlinks results.
		resolved, err = filepath.EvalSymlinks(w.root)
		if err != nil {
			return fmt.Errorf("EvalSymlinks: %w", err)
		}
		info, err = os.Lstat(resolved)
		if err != nil {
			return fmt.Errorf("Lstat: %w", err)
		}
	}
	w.resolvedRoot = resolved
	return w.visit(w.root, resolved, false, info, visit)
}

func (w *walker) visit(walkPath, resolved string, viaLink bool, info fs.FileInfo, visit func(string) error) error {
	if w.symlinks {
		if _, ok := w.seen[resolved]; ok && viaLink {
			return nil
		}
	}
	// A skipped directory is not marked as visited, so that a link to it
	// named by --path is still followed when the walk reaches it later.
	if info.IsDir() && walkPath != w.root && w.skipDir != nil && w.skipDir(walkPath) {
		return nil
	}
	if w.symlinks {
		w.seen[resolved] = struct{}{}
	}
	if !info.IsDir() {
		if !info.Mode().IsRegular() || filepath.Ext(walkPath) != ".proto" {
			return nil
		}
		return visit(walkPath)
	}
	dir, err := os.Open(resolved)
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
		subResolved := filepath.Join(resolved, name)
		subInfo, err := os.Lstat(subResolved)
		if err != nil {
			return fmt.Errorf("Lstat: %w", err)
		}
		subViaLink := viaLink
		if subInfo.Mode()&fs.ModeSymlink != 0 && w.symlinks {
			target, err := filepath.EvalSymlinks(subResolved)
			if errors.Is(err, os.ErrNotExist) {
				// A broken symlink is ignored, as in buf.
				continue
			}
			if err != nil {
				return fmt.Errorf("EvalSymlinks: %w", err)
			}
			subInfo, err = os.Lstat(target)
			if err != nil {
				return fmt.Errorf("Lstat: %w", err)
			}
			if w.skipsTarget(subWalk, target, subInfo.IsDir()) {
				continue
			}
			subResolved = target
			subViaLink = true
		}
		if err := w.visit(subWalk, subResolved, subViaLink, subInfo, visit); err != nil {
			return err
		}
	}
	return nil
}

// skipsTarget reports whether the symlink reached at walkPath, resolving to
// target, is left out: when any directory the target lies in or is, below
// the deepest directory shared with the root, is skipped. For a target below
// the root these are the directories the walk would skip if it reached the
// target directly; for a target outside the root, those of its own branch.
func (w *walker) skipsTarget(walkPath, target string, isDir bool) bool {
	if w.skipTarget == nil {
		return false
	}
	dir := target
	if !isDir {
		dir = filepath.Dir(target)
	}
	shared := w.resolvedRoot
	for !containsPath(shared, dir) && filepath.Dir(shared) != shared {
		shared = filepath.Dir(shared)
	}
	for dir != shared {
		if w.skipTarget(walkPath, dir) {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return false
}
