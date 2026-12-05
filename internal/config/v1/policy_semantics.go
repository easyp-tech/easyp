package v1

import (
	"fmt"
	"slices"
	"strings"

	"github.com/easyp-tech/easyp/internal/config"
)

// validateSemantics checks the entire policy even when the caller only uses
// lint or breaking settings. It also covers policies assembled without YAML.
func (p Policy) validateSemantics() error {
	if p.Version != "" && p.Version != "v1" {
		return fmt.Errorf("easyp.yaml version must be v1")
	}
	switch p.Linters.Default {
	case "", "NONE", "MINIMAL", "BASIC", "STANDARD", "COMMENTS":
	default:
		return fmt.Errorf("unknown v1 linter preset %q", p.Linters.Default)
	}
	if err := p.validateLintSelections(); err != nil {
		return fmt.Errorf("validateLintSelections: %w", err)
	}
	if err := p.Linters.validatePaths(); err != nil {
		return fmt.Errorf("validatePaths: %w", err)
	}
	if err := p.Breaking.validatePaths(); err != nil {
		return fmt.Errorf("validatePaths: %w", err)
	}
	if _, err := ParsePolicyReference(p.Linters.Extends); err != nil {
		return fmt.Errorf("linters.extends: %w", err)
	}
	if _, err := ParsePolicyReference(p.Breaking.Extends); err != nil {
		return fmt.Errorf("breaking.extends: %w", err)
	}
	if err := config.ValidateBreakingCategories(p.Breaking.Categories); err != nil {
		return err
	}
	if err := validateBreakingBaseline(p.Breaking.Baseline); err != nil {
		return err
	}
	// Sort map keys so multiple invalid settings produce a deterministic error.
	rules := make([]string, 0, len(p.Linters.Settings))
	for rule := range p.Linters.Settings {
		rules = append(rules, rule)
	}
	slices.Sort(rules)
	for _, rule := range rules {
		switch rule {
		case "ENUM_ZERO_VALUE_SUFFIX", "SERVICE_SUFFIX":
		default:
			return fmt.Errorf("unsupported linters.settings rule %q", rule)
		}
		fields := make([]string, 0, len(p.Linters.Settings[rule]))
		for field := range p.Linters.Settings[rule] {
			fields = append(fields, field)
		}
		slices.Sort(fields)
		for _, field := range fields {
			if field != "suffix" {
				return fmt.Errorf("linters.settings.%s: unsupported setting %q", rule, field)
			}
		}
	}
	return nil
}

func validateBreakingBaseline(baseline string) error {
	if baseline == "" {
		return nil
	}
	if strings.ContainsAny(baseline, " \t\r\n") {
		return fmt.Errorf("breaking.baseline must be empty, a Git ref, or git:<ref>")
	}
	if scheme, rest, hasColon := strings.Cut(baseline, ":"); hasColon {
		if scheme != "git" || rest == "" {
			return fmt.Errorf("breaking.baseline must be empty, a Git ref, or git:<ref>")
		}
	}
	return nil
}
