package api

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/easyp-tech/easyp/internal/core/path_helpers"
)

// breakingIgnoreMatcher binds breaking.ignore path and glob patterns to their
// owning policy directory, not the Git root.
func breakingIgnoreMatcher(repositoryRoot, policyRoot string, ignores []string) (func(string) bool, error) {
	if len(ignores) == 0 {
		return nil, nil
	}
	policyRel, err := filepath.Rel(repositoryRoot, policyRoot)
	if err != nil || (policyRel != "." && !filepath.IsLocal(policyRel)) {
		return nil, fmt.Errorf("breaking.ignore path leaves the repository")
	}
	policyRel = filepath.Clean(policyRel)
	matchers := make([]path_helpers.PathMatcher, 0, len(ignores))
	for _, ignored := range ignores {
		if strings.TrimSpace(ignored) == "" {
			return nil, fmt.Errorf("breaking.ignore requires a nonempty policy-relative path: %q", ignored)
		}
		matcher, err := path_helpers.NewPathMatcher(ignored)
		if err != nil {
			return nil, fmt.Errorf("breaking.ignore %q: %w", ignored, err)
		}
		matchers = append(matchers, matcher)
	}
	return func(repoRelPath string) bool {
		candidate := filepath.FromSlash(repoRelPath)
		if policyRel != "." {
			rel, err := filepath.Rel(policyRel, candidate)
			if err != nil || !filepath.IsLocal(rel) {
				return false
			}
			candidate = rel
		}
		slashCandidate := filepath.ToSlash(candidate)
		for _, matcher := range matchers {
			if matcher.Matches(slashCandidate) {
				return true
			}
		}
		return false
	}, nil
}
