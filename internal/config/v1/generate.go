package v1

import (
	"bytes"
	"fmt"
	"io"

	"gopkg.in/yaml.v3"

	"github.com/easyp-tech/easyp/internal/config"
)

// Generate is the consumer-side v1 file. Producer policy and legacy inputs
// remain outside this file.
type Generate struct {
	Version                  string         `yaml:"version"`
	InheritedGoPackagePrefix bool           `yaml:"-"`
	Inputs                   GenerateInputs `yaml:"inputs"`
	Managed                  ManagedMode    `yaml:"managed"`
	Plugins                  []Plugin       `yaml:"plugins"`
}

// GenerateInputs selects module sources for code generation.
type GenerateInputs struct {
	Modules  []GenerateModule `yaml:"modules"`
	Packages []string         `yaml:"packages"`
	Paths    []string         `yaml:"paths"`
}

// ManagedMode configures managed descriptor options and Go package-prefix rules.
type ManagedMode struct {
	Enabled  *bool                        `yaml:"enabled,omitempty"`
	Go       GoOptions                    `yaml:"go,omitempty"`
	Disable  []config.ManagedDisableRule  `yaml:"disable,omitempty"`
	Override []config.ManagedOverrideRule `yaml:"override,omitempty"`
}

// HasSourceSelectors reports whether either the project or a selected module
// restricts generated sources.
func (g GenerateInputs) HasSourceSelectors() bool {
	if len(g.Packages) > 0 || len(g.Paths) > 0 {
		return true
	}
	for _, module := range g.Modules {
		if module.HasSourceSelectors() {
			return true
		}
	}
	return false
}

// EffectiveEnabled reports whether full managed mode is active.
// An explicit enabled boolean always wins. When omitted, override rules
// activate managed mode, and disable rules activate managed mode unless
// go.package_prefix is already narrowing generation to Go-only mode.
func (m ManagedMode) EffectiveEnabled() bool {
	if m.Enabled != nil {
		return *m.Enabled
	}
	if len(m.Override) > 0 {
		return true
	}
	hasGoPrefix := m.Go.PackagePrefix != nil && *m.Go.PackagePrefix != ""
	return len(m.Disable) > 0 && !hasGoPrefix
}

// Validate checks managed mode disable and override rules.
func (m ManagedMode) Validate() error {
	for i, rule := range m.Disable {
		if err := rule.Validate(); err != nil {
			return fmt.Errorf("disable rule %d: %w", i, err)
		}
	}
	for i, rule := range m.Override {
		if err := rule.Validate(); err != nil {
			return fmt.Errorf("override rule %d: %w", i, err)
		}
	}
	return nil
}

// GoOptions controls the Go package prefix. A nil prefix allows inheritance.
type GoOptions struct {
	PackagePrefix *string `yaml:"package_prefix,omitempty"`
}

// ParseGenerate reads and validates a v1 generation configuration.
func ParseGenerate(r io.Reader) (Generate, error) {
	raw, err := expandConfigYAML(r)
	if err != nil {
		return Generate{}, fmt.Errorf("expandConfigYAML: %w", err)
	}
	var result Generate
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	if err := decoder.Decode(&result); err != nil {
		return Generate{}, fmt.Errorf("decode easyp.gen.yaml: %w", err)
	}
	if err := requireSingleYAMLDocument(decoder, GenerateFile); err != nil {
		return Generate{}, err
	}
	if result.Version == "" {
		result.Version = "v1"
	}
	if result.Version != "v1" {
		return Generate{}, fmt.Errorf("easyp.gen.yaml version must be v1")
	}
	for i, module := range result.Inputs.Modules {
		if err := module.Validate(); err != nil {
			return Generate{}, fmt.Errorf("inputs.modules[%d]: %w", i, err)
		}
	}
	if err := ValidatePackageSelectors(result.Inputs.Packages); err != nil {
		return Generate{}, err
	}
	if err := ValidatePathSelectors(result.Inputs.Paths); err != nil {
		return Generate{}, err
	}
	if err := result.Managed.Validate(); err != nil {
		return Generate{}, fmt.Errorf("managed: %w", err)
	}
	for i, plugin := range result.Plugins {
		if err := plugin.Validate(); err != nil {
			return Generate{}, fmt.Errorf("plugins[%d]: %w", i, err)
		}
	}
	if err := yamlValidationError(GenerateFile, validateLiteralYAML(raw, generateSchema, nil)); err != nil {
		return Generate{}, err
	}
	return result, nil
}
