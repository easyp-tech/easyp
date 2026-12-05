package v1

import (
	"fmt"
	"strings"

	"github.com/easyp-tech/easyp/internal/core/path_helpers"
)

func validateIgnorePaths(field string, paths []string) error {
	for i, pattern := range paths {
		if strings.TrimSpace(pattern) == "" {
			return fmt.Errorf("%s[%d]: path must not be empty", field, i)
		}
		_, err := path_helpers.NewPathMatcher(pattern)
		if err != nil {
			return fmt.Errorf("%s[%d]: %w", field, i, err)
		}
	}
	return nil
}

func (p LinterPolicy) validatePaths() error {
	if err := validateIgnorePaths("linters.ignore", p.Ignore); err != nil {
		return err
	}
	for i, rule := range p.ExcludeRules {
		_, err := path_helpers.NewPathMatcher(rule.Path)
		if err != nil {
			return fmt.Errorf("linters.exclude_rules[%d].path: %w", i, err)
		}
	}
	return nil
}

func (p BreakingPolicy) validatePaths() error {
	return validateIgnorePaths("breaking.ignore", p.Ignore)
}

// ExclusionsForPath selects exclusions for a slash-separated path relative to
// the policy file supplying the effective linters section. Matching linters.ignore
// entries or a matching exclude_rules entry with an empty linter list suppress the
// whole file; pathless rules apply to every file in the policy.
func (p LinterPolicy) ExclusionsForPath(relativePath string) ([]string, bool, error) {
	for i, pattern := range p.Ignore {
		if strings.TrimSpace(pattern) == "" {
			return nil, false, fmt.Errorf("linters.ignore[%d]: path must not be empty", i)
		}
		matcher, err := path_helpers.NewPathMatcher(pattern)
		if err != nil {
			return nil, false, fmt.Errorf("linters.ignore[%d]: %w", i, err)
		}
		if matcher.Matches(relativePath) {
			return nil, true, nil
		}
	}
	var linters []string
	var all bool
	for i, rule := range p.ExcludeRules {
		matcher, err := path_helpers.NewPathMatcher(rule.Path)
		if err != nil {
			return nil, false, fmt.Errorf("linters.exclude_rules[%d].path: %w", i, err)
		}
		if rule.Path != "" && !matcher.Matches(relativePath) {
			continue
		}
		if len(rule.Linters) == 0 {
			all = true
		}
		linters = append(linters, rule.Linters...)
	}
	return linters, all, nil
}
