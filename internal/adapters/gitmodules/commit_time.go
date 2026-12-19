package gitmodules

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/easyp-tech/easyp/internal/adapters/gitcommand"
	v1 "github.com/easyp-tech/easyp/internal/config/v1"
)

const maxAncestryWalk = 4096

// CachedCommitTime reports the UTC committer date of a full commit using only
// locally cached bare object stores. It never contacts a remote, resolves BSR
// dependencies, or writes snapshots or source bindings.
func (c *Cache) CachedCommitTime(ctx context.Context, source, commit string) (time.Time, error) {
	commit = strings.ToLower(strings.TrimSpace(commit))
	if !v1.IsCommitRef(commit) {
		return time.Time{}, fmt.Errorf("commit %q is not a full Git commit", commit)
	}
	ctx = c.operationContext(ctx, source, commit)
	stamp, found, err := c.cachedCommitTime(ctx, source, commit)
	if err != nil {
		return time.Time{}, err
	}
	if !found {
		return time.Time{}, fmt.Errorf("commit %s for %s is not in local object cache", commit, source)
	}
	return stamp, nil
}

// CommitTime reports the UTC committer date of a full commit.
// A cached object is read in place under the object-repository lock with zero
// network calls. On a cold cache miss it fetches only Git objects into the bare
// object store without running full module Fetch, BSR resolution, or writing
// unpinned snapshots into modules/ or sources/.
func (c *Cache) CommitTime(ctx context.Context, source, commit string) (time.Time, error) {
	commit = strings.ToLower(strings.TrimSpace(commit))
	if !v1.IsCommitRef(commit) {
		return time.Time{}, fmt.Errorf("commit %q is not a full Git commit", commit)
	}
	ctx = c.operationContext(ctx, source, commit)
	if stamp, found, err := c.cachedCommitTime(ctx, source, commit); err != nil {
		return time.Time{}, err
	} else if found {
		return stamp, nil
	}
	if _, err := gitcommand.Timeout(); err != nil {
		return time.Time{}, fmt.Errorf("Timeout: %w", err)
	}
	candidates, err := v1GitModuleCandidates(source, c.proxy)
	if err != nil {
		return time.Time{}, fmt.Errorf("v1GitModuleCandidates: %w", err)
	}
	objectsRoot := filepath.Join(c.root, "objects")
	if err := os.MkdirAll(objectsRoot, 0o700); err != nil {
		return time.Time{}, fmt.Errorf("MkdirAll: %w", err)
	}
	var firstErr, moduleErr error
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return time.Time{}, fmt.Errorf("Err: %w", err)
		}
		candidateCtx := gitcommand.WithAttributes(ctx, slog.String("repository", candidate.remote), slog.String("module_directory", candidate.subdir))
		repository := filepath.Join(objectsRoot, v1CacheSourceKey(candidate.remote))
		stamp, cloned, fetchErr := fetchObjectCommitTime(candidateCtx, repository, candidate.remote, commit)
		if fetchErr == nil {
			return stamp, nil
		}
		if gitcommand.Interrupted(fetchErr) {
			return time.Time{}, fmt.Errorf("fetchObjectCommitTime: %w", fetchErr)
		}
		if firstErr == nil {
			firstErr = fetchErr
		}
		if cloned {
			moduleErr = fetchErr
		}
	}
	if moduleErr != nil {
		return time.Time{}, fmt.Errorf("%s: %w", source, moduleErr)
	}
	return time.Time{}, fmt.Errorf("%s: could not date commit %s: %w", source, commit, firstErr)
}

// IsCommitAncestor reports whether ancestor is reachable from descendant by
// walking parent headers of locally cached commit objects under the object
// repository lock. It uses raw commit objects (`git cat-file commit`), so it
// works even when commits were fetched with `--depth=1` and never hits the
// network or writes to disk.
func (c *Cache) IsCommitAncestor(ctx context.Context, source, ancestor, descendant string) (bool, error) {
	ancestor = strings.ToLower(strings.TrimSpace(ancestor))
	descendant = strings.ToLower(strings.TrimSpace(descendant))
	if !v1.IsCommitRef(ancestor) {
		return false, fmt.Errorf("ancestor %q is not a full Git commit", ancestor)
	}
	if !v1.IsCommitRef(descendant) {
		return false, fmt.Errorf("descendant %q is not a full Git commit", descendant)
	}
	if ancestor == descendant {
		return true, nil
	}
	ctx = c.operationContext(ctx, source, descendant)
	repositories, err := c.cachedObjectRepositories(source, descendant)
	if err != nil {
		return false, err
	}
	for _, repository := range repositories {
		if err := ctx.Err(); err != nil {
			return false, fmt.Errorf("Err: %w", err)
		}
		if _, err := os.Stat(repository); err != nil {
			continue
		}
		isAncestor, err := isCachedCommitAncestor(ctx, repository, ancestor, descendant)
		if err != nil {
			return false, err
		}
		if isAncestor {
			return true, nil
		}
	}
	return false, nil
}

func (c *Cache) cachedCommitTime(ctx context.Context, source, commit string) (time.Time, bool, error) {
	repositories, err := c.cachedObjectRepositories(source, commit)
	if err != nil {
		return time.Time{}, false, err
	}
	for _, repository := range repositories {
		if err := ctx.Err(); err != nil {
			return time.Time{}, false, fmt.Errorf("Err: %w", err)
		}
		if _, err := os.Stat(repository); err != nil {
			continue
		}
		stamp, found, err := readLockedCachedCommitTime(ctx, repository, commit)
		if err != nil {
			return time.Time{}, false, err
		}
		if found {
			return stamp, true, nil
		}
	}
	return time.Time{}, false, nil
}

func (c *Cache) cachedObjectRepositories(source, commit string) ([]string, error) {
	candidates, err := v1GitModuleCandidates(source, c.proxy)
	if err != nil {
		return nil, fmt.Errorf("v1GitModuleCandidates: %w", err)
	}
	repositories := make([]string, 0, len(candidates)+1)
	seen := make(map[string]bool, len(candidates)+1)
	appendRepo := func(path string) {
		clean := filepath.Clean(path)
		if !seen[clean] {
			seen[clean] = true
			repositories = append(repositories, clean)
		}
	}
	if bound, err := readSourceBinding(c.root, v1.LockedModule{Source: source, Commit: commit}); err == nil {
		appendRepo(bound)
	}
	for _, candidate := range candidates {
		appendRepo(filepath.Join(c.root, "objects", v1CacheSourceKey(candidate.remote)))
	}
	return repositories, nil
}

func readLockedCachedCommitTime(ctx context.Context, repository, commit string) (time.Time, bool, error) {
	unlock, err := lockObjectRepository(ctx, repository+".lock")
	if err != nil {
		return time.Time{}, false, fmt.Errorf("lockObjectRepository: %w", err)
	}
	defer unlock()
	if _, err := os.Stat(filepath.Join(repository, "HEAD")); err != nil {
		return time.Time{}, false, nil
	}
	if _, err := gitV1(ctx, repository, "cat-file", "-e", commit+"^{commit}"); err != nil {
		if gitcommand.Interrupted(err) {
			return time.Time{}, false, fmt.Errorf("gitV1: %w", err)
		}
		return time.Time{}, false, nil
	}
	stamp, err := readCommitterTime(ctx, repository, commit)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("readCommitterTime: %w", err)
	}
	return stamp, true, nil
}

func fetchObjectCommitTime(ctx context.Context, repository, remote, commit string) (time.Time, bool, error) {
	unlock, err := lockObjectRepository(ctx, repository+".lock")
	if err != nil {
		return time.Time{}, false, fmt.Errorf("lockObjectRepository: %w", err)
	}
	defer unlock()
	cloned, err := ensureObjectRepositoryCommit(ctx, repository, remote, commit)
	if err != nil {
		return time.Time{}, cloned, err
	}
	stamp, err := readCommitterTime(ctx, repository, commit)
	if err != nil {
		return time.Time{}, true, fmt.Errorf("readCommitterTime: %w", err)
	}
	return stamp, true, nil
}

func isCachedCommitAncestor(ctx context.Context, repository, ancestor, descendant string) (bool, error) {
	unlock, err := lockObjectRepository(ctx, repository+".lock")
	if err != nil {
		return false, fmt.Errorf("lockObjectRepository: %w", err)
	}
	defer unlock()
	if _, err := os.Stat(filepath.Join(repository, "HEAD")); err != nil {
		return false, nil
	}
	if _, err := gitV1(ctx, repository, "cat-file", "-e", descendant+"^{commit}"); err != nil {
		if gitcommand.Interrupted(err) {
			return false, fmt.Errorf("gitV1: %w", err)
		}
		return false, nil
	}
	queue := []string{descendant}
	visited := map[string]bool{descendant: true}
	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return false, fmt.Errorf("Err: %w", err)
		}
		current := queue[0]
		queue = queue[1:]
		raw, err := gitV1(ctx, repository, "cat-file", "commit", current)
		if err != nil {
			if gitcommand.Interrupted(err) {
				return false, fmt.Errorf("gitV1: %w", err)
			}
			// Parent commit object is not present in the local shallow cache.
			continue
		}
		for _, parent := range parseCommitParents(raw) {
			if parent == ancestor {
				return true, nil
			}
			if !visited[parent] && len(visited) < maxAncestryWalk {
				visited[parent] = true
				queue = append(queue, parent)
			}
		}
	}
	return false, nil
}

func parseCommitParents(raw string) []string {
	var parents []string
	for _, line := range strings.Split(raw, "\n") {
		if line == "" {
			break
		}
		if parent, ok := strings.CutPrefix(line, "parent "); ok {
			parent = strings.ToLower(strings.TrimSpace(parent))
			if v1.IsCommitRef(parent) {
				parents = append(parents, parent)
			}
		}
	}
	return parents
}
