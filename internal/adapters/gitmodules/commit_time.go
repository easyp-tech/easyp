package gitmodules

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	v1 "github.com/easyp-tech/easyp/internal/config/v1"
)

// CommitTime reports the UTC committer date of a full commit.
// A cached object is read in place. A missing object is fetched and dated.
func (c *Cache) CommitTime(ctx context.Context, source, commit string) (time.Time, error) {
	commit = strings.ToLower(strings.TrimSpace(commit))
	if !v1.IsCommitRef(commit) {
		return time.Time{}, fmt.Errorf("commit %q is not a full Git commit", commit)
	}
	candidates, err := v1GitModuleCandidates(source, c.proxy)
	if err != nil {
		return time.Time{}, fmt.Errorf("v1GitModuleCandidates: %w", err)
	}
	for _, candidate := range candidates {
		repository := filepath.Join(c.root, "objects", v1CacheSourceKey(candidate.remote))
		if _, err := gitV1(ctx, repository, "cat-file", "-e", commit+"^{commit}"); err != nil {
			continue
		}
		stamp, err := readCommitterTime(ctx, repository, commit)
		if err != nil {
			return time.Time{}, fmt.Errorf("readCommitterTime: %w", err)
		}
		return stamp, nil
	}
	fetched, err := c.Fetch(ctx, source, commit)
	if err != nil {
		return time.Time{}, fmt.Errorf("Fetch: %w", err)
	}
	if fetched.CommitTime.IsZero() {
		return time.Time{}, fmt.Errorf("module %s commit %s has no committer date", source, commit)
	}
	return fetched.CommitTime, nil
}
