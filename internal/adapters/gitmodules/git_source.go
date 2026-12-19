package gitmodules

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/semver"

	"github.com/easyp-tech/easyp/internal/adapters/gitcommand"
	v1 "github.com/easyp-tech/easyp/internal/config/v1"
)

type v1GitModuleCandidate struct {
	remote string
	subdir string
}

func (candidate v1GitModuleCandidate) tag(version string) string {
	if candidate.subdir == "" {
		return version
	}
	return filepath.ToSlash(candidate.subdir) + "/" + version
}

// v1GitModuleCandidates tries the complete module identity first, then each
// parent Git URL with the removed suffix as its module directory. The module
// manifest at that suffix confirms the candidate at the requested revision.
// A non-empty proxy replaces the remote host and leaves the module identity unchanged.
func v1GitModuleCandidates(source, proxy string) ([]v1GitModuleCandidate, error) {
	major, err := v1.ModulePathMajor(source)
	if err != nil {
		return nil, fmt.Errorf("ModulePathMajor: %w", err)
	}
	// A slash major suffix identifies the module, not the repository or tag prefix.
	if strings.HasPrefix(major, "/") && !strings.Contains(source, "://") {
		source = strings.TrimSuffix(source, major)
	}
	if filepath.IsAbs(source) {
		return localV1GitModuleCandidates(source), nil
	}
	if strings.Contains(source, "://") {
		parsed, err := url.Parse(source)
		if err != nil || parsed.Host == "" || parsed.RawQuery != "" || parsed.Fragment != "" {
			return nil, fmt.Errorf("invalid Git module URL %q", source)
		}
		if strings.HasPrefix(major, "/") {
			parsed.Path = strings.TrimSuffix(parsed.Path, major)
		}
		parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
		if !validV1GitModuleParts(parts) {
			return nil, fmt.Errorf("invalid Git module URL %q", source)
		}
		return pathV1GitModuleCandidates(parts, func(prefix []string) string {
			candidate := *parsed
			candidate.Path = "/" + strings.Join(prefix, "/")
			candidate.RawPath = ""
			if proxy != "" {
				candidate.Host = proxy
			}
			return candidate.String()
		}, 1), nil
	}
	parts := strings.Split(strings.Trim(source, "/"), "/")
	if len(parts) < 2 || !validV1GitModuleParts(parts) {
		return nil, fmt.Errorf("invalid Git module identity %q", source)
	}
	return pathV1GitModuleCandidates(parts, func(prefix []string) string {
		return "https://" + strings.Join(proxyModulePrefix(prefix, proxy), "/")
	}, 2), nil
}

// proxyModulePrefix replaces the first path component when a fetch host is configured.
func proxyModulePrefix(prefix []string, proxy string) []string {
	if proxy == "" || len(prefix) == 0 {
		return prefix
	}
	return append([]string{proxy}, prefix[1:]...)
}

func validV1GitModuleParts(parts []string) bool {
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return len(parts) > 0
}

func localV1GitModuleCandidates(source string) []v1GitModuleCandidate {
	clean := filepath.Clean(source)
	candidates := []v1GitModuleCandidate{{remote: clean}}

	if localGitRoot(clean) {
		return candidates
	}
	// The requested revision may predate removal of the module directory or
	// replacement of any path component by a file. ReadGitDependencyAt verifies
	// identity in that revision; a repository candidate alone does not make an
	// unrelated directory a module.
	for remote := filepath.Dir(clean); remote != filepath.Dir(remote); remote = filepath.Dir(remote) {
		if localGitRoot(remote) {
			return appendLocalV1GitCandidate(candidates, remote, clean)
		}
	}
	return candidates
}

func localGitRoot(path string) bool {
	_, err := os.Stat(filepath.Join(path, ".git"))
	return err == nil
}

func appendLocalV1GitCandidate(candidates []v1GitModuleCandidate, remote, clean string) []v1GitModuleCandidate {
	subdir, err := filepath.Rel(remote, clean)
	if err != nil || !filepath.IsLocal(subdir) {
		return candidates
	}
	return append(candidates, v1GitModuleCandidate{remote: remote, subdir: subdir})
}

func pathV1GitModuleCandidates(parts []string, remote func([]string) string, minParts int) []v1GitModuleCandidate {
	var candidates []v1GitModuleCandidate
	for length := len(parts); length >= minParts; length-- {
		candidates = append(candidates, v1GitModuleCandidate{
			remote: remote(parts[:length]),
			subdir: strings.Join(parts[length:], "/"),
		})
	}
	return candidates
}

func findV1GitModuleTag(ctx context.Context, source, version, proxy string) (v1GitModuleCandidate, string, error) {
	candidates, err := v1GitModuleCandidates(source, proxy)
	if err != nil {
		return v1GitModuleCandidate{}, "", fmt.Errorf("v1GitModuleCandidates: %w", err)
	}
	var firstErr error
	foundRepository := false
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return v1GitModuleCandidate{}, "", fmt.Errorf("Err: %w", err)
		}
		tags, err := remoteModuleTags(ctx, candidate)
		if err != nil {
			if gitcommand.Interrupted(err) {
				return v1GitModuleCandidate{}, "", fmt.Errorf("remoteModuleTags: %w", err)
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		foundRepository = true
		name, ok, err := selectModuleTag(tags, version)
		if err != nil {
			return v1GitModuleCandidate{}, "", fmt.Errorf("selectModuleTag: %w", err)
		}
		if ok {
			return candidate, name, nil
		}
	}
	if !foundRepository && firstErr != nil {
		return v1GitModuleCandidate{}, "", fmt.Errorf("could not query Git tags for %s@%s; check repository access and credentials: %w", source, version, firstErr)
	}
	return v1GitModuleCandidate{}, "", fmt.Errorf("git tag %s@%s was not found", source, version)
}

func listV1ModuleTags(ctx context.Context, source, proxy string) ([]string, error) {
	candidates, err := v1GitModuleCandidates(source, proxy)
	if err != nil {
		return nil, fmt.Errorf("v1GitModuleCandidates: %w", err)
	}
	var firstErr error
	foundRepository := false
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("Err: %w", err)
		}
		versions, err := listV1CandidateTags(ctx, candidate)
		if err != nil {
			if gitcommand.Interrupted(err) {
				return nil, fmt.Errorf("listV1CandidateTags: %w", err)
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		foundRepository = true
		versions = slices.DeleteFunc(versions, func(version string) bool {
			return v1.ValidateModuleVersion(source, version) != nil
		})
		if len(versions) > 0 {
			return versions, nil
		}
	}
	if !foundRepository && firstErr != nil {
		return nil, fmt.Errorf("git tags for %s: %w", source, firstErr)
	}
	return nil, nil
}

type moduleTag struct {
	name   string
	commit string
}

func canonicalModuleTagVersion(name string) (string, bool) {
	if canonical, ok := v1.NormalizeTagVersion(name); ok {
		return canonical, true
	}
	if semver.IsValid(name) && semver.Build(name) != "+incompatible" {
		return name, true
	}
	return "", false
}

func listV1CandidateTags(ctx context.Context, candidate v1GitModuleCandidate) ([]string, error) {
	tags, err := remoteModuleTags(ctx, candidate)
	if err != nil {
		return nil, fmt.Errorf("remoteModuleTags: %w", err)
	}
	seen := make(map[string]struct{})
	for _, tag := range tags {
		if canonical, ok := canonicalModuleTagVersion(tag.name); ok {
			seen[canonical] = struct{}{}
		}
	}
	versions := make([]string, 0, len(seen))
	for version := range seen {
		versions = append(versions, version)
	}
	slices.Sort(versions)
	return versions, nil
}

func remoteModuleTags(ctx context.Context, candidate v1GitModuleCandidate) ([]moduleTag, error) {
	ctx = gitcommand.WithAttributes(ctx, slog.String("repository", candidate.remote), slog.String("module_directory", candidate.subdir))
	raw, err := gitV1(ctx, "", "ls-remote", "--tags", "--", candidate.remote)
	if err != nil {
		return nil, fmt.Errorf("ls-remote %s: %w", candidate.remote, err)
	}
	type hit struct {
		commit string
		peeled bool
	}
	hits := make(map[string]*hit)
	var order []string
	for _, line := range strings.Split(raw, "\n") {
		hash, ref, ok := strings.Cut(line, "\t")
		if !ok || !strings.HasPrefix(ref, "refs/tags/") || !v1.IsCommitRef(hash) {
			continue
		}
		peeled := strings.HasSuffix(ref, "^{}")
		tag := strings.TrimSuffix(strings.TrimPrefix(ref, "refs/tags/"), "^{}")
		if candidate.subdir != "" {
			prefix := filepath.ToSlash(candidate.subdir) + "/"
			if !strings.HasPrefix(tag, prefix) {
				continue
			}
			tag = strings.TrimPrefix(tag, prefix)
		}
		current := hits[tag]
		if current == nil {
			hits[tag] = &hit{commit: strings.ToLower(hash), peeled: peeled}
			order = append(order, tag)
			continue
		}
		if peeled {
			current.commit = strings.ToLower(hash)
			current.peeled = true
		}
	}
	tags := make([]moduleTag, 0, len(order))
	for _, name := range order {
		tags = append(tags, moduleTag{name: name, commit: hits[name].commit})
	}
	return tags, nil
}

// selectModuleTag matches a requested semantic version to the Git tag that
// publishes it. Exact valid non-+incompatible SemVer tags (including short
// forms such as v1 and v1.2) match directly, and a numeric major.minor.patch
// tag such as 0.0.326 satisfies v0.0.326. Both names are accepted only when
// they peel to the same commit.
func selectModuleTag(tags []moduleTag, version string) (string, bool, error) {
	requested := strings.TrimSuffix(version, "+incompatible")
	canonical, ok := canonicalModuleTagVersion(requested)
	if !ok {
		canonical = requested
	}
	var matches []moduleTag
	for _, tag := range tags {
		normalized, valid := canonicalModuleTagVersion(tag.name)
		if valid && normalized == canonical {
			matches = append(matches, tag)
		}
	}
	if len(matches) == 0 {
		return "", false, nil
	}
	commit := strings.ToLower(matches[0].commit)
	names := make([]string, 0, len(matches))
	diverged := false
	for _, match := range matches {
		names = append(names, match.name)
		if strings.ToLower(match.commit) != commit {
			diverged = true
		}
	}
	if diverged {
		slices.Sort(names)
		return "", false, fmt.Errorf("git tags %s resolve to different commits", strings.Join(names, " and "))
	}
	for _, match := range matches {
		if match.name == canonical {
			return match.name, true, nil
		}
	}
	return matches[0].name, true, nil
}
