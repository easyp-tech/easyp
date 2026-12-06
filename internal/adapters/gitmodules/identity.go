package gitmodules

import (
	"context"
	"net/url"
	"path/filepath"
	"strings"
)

// WorkspaceIdentity returns the origin module identity for a repository root, or an empty string.
func WorkspaceIdentity(ctx context.Context, root string) string {
	canonicalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return ""
	}
	root = canonicalRoot
	repoRoot, err := gitV1(ctx, root, "rev-parse", "--show-toplevel")
	if err != nil || filepath.Clean(strings.TrimSpace(repoRoot)) != filepath.Clean(root) {
		return ""
	}
	// Read the declared identity, not a transport URL rewritten by insteadOf.
	raw, err := gitV1(ctx, root, "config", "--get", "remote.origin.url")
	if err != nil {
		return ""
	}
	remote := strings.TrimSpace(raw)
	if strings.Contains(remote, "://") {
		parsed, err := url.Parse(remote)
		if err != nil || parsed.Host == "" {
			return ""
		}
		return strings.TrimSuffix(parsed.Host+"/"+strings.TrimPrefix(parsed.Path, "/"), ".git")
	}
	if _, rest, ok := strings.Cut(remote, "@"); ok {
		host, path, ok := strings.Cut(rest, ":")
		if ok && host != "" && path != "" {
			return strings.TrimSuffix(host+"/"+path, ".git")
		}
	}
	return ""
}

// WorkspaceDefaultBranch returns the repository's default Git branch name for
// breaking-change baselines, falling back to "main" outside Git or when unset.
func WorkspaceDefaultBranch(ctx context.Context, root string) string {
	canonicalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "main"
	}
	if _, err := gitV1(ctx, canonicalRoot, "rev-parse", "--is-inside-work-tree"); err != nil {
		return "main"
	}
	if ref, err := gitV1(ctx, canonicalRoot, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		if branch := strings.TrimPrefix(strings.TrimSpace(ref), "origin/"); branch != "" {
			return branch
		}
	}
	for _, ref := range []string{"refs/heads/main", "refs/remotes/origin/main"} {
		if _, err := gitV1(ctx, canonicalRoot, "rev-parse", "--verify", "--quiet", ref); err == nil {
			return "main"
		}
	}
	for _, ref := range []string{"refs/heads/master", "refs/remotes/origin/master"} {
		if _, err := gitV1(ctx, canonicalRoot, "rev-parse", "--verify", "--quiet", ref); err == nil {
			return "master"
		}
	}
	if head, err := gitV1(ctx, canonicalRoot, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		switch branch := strings.TrimSpace(head); branch {
		case "main", "master", "trunk", "develop":
			return branch
		}
	}
	return "main"
}
