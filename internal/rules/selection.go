package rules

import (
	"errors"
	"fmt"

	"github.com/easyp-tech/easyp/internal/config"
	"github.com/easyp-tech/easyp/internal/core"
	"slices"
)

// ValidateNames checks every legacy v0 rule/group, including names that will be disabled.
func ValidateNames(names []string) error {
	return validateAllowedNames(names, AllLintUseValues())
}

// ValidateV1Names checks every v1 rule/group selector, including names that will be disabled.
// The executable registry is also the source for v1 schemas and completion values.
func ValidateV1Names(names []string) error {
	return validateAllowedNames(names, AllV1LintUseValues())
}

func validateAllowedNames(names, allowed []string) error {
	var issues []error
	for _, name := range names {
		if !slices.Contains(allowed, name) {
			issues = append(issues, fmt.Errorf("%w: %s", core.ErrInvalidRule, name))
		}
	}
	return errors.Join(issues...)
}

func validateConfigRuleNames(cfg config.LintConfig) error {
	var issues []error
	for _, selection := range []struct {
		path  string
		names []string
	}{
		{path: "use", names: cfg.Use}, {path: "except", names: cfg.Except},
	} {
		err := ValidateNames(selection.names)
		if err != nil {
			issues = append(issues, fmt.Errorf("%s: %w", selection.path, err))
		}
	}
	keys := make([]string, 0, len(cfg.IgnoreOnly))
	for name := range cfg.IgnoreOnly {
		keys = append(keys, name)
	}
	slices.Sort(keys)
	err := ValidateNames(keys)
	if err != nil {
		issues = append(issues, fmt.Errorf("ignore_only: %w", err))
	}
	return errors.Join(issues...)
}
