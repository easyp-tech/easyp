package v1

import (
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/mod/semver"
)

const (
	bsrModulePattern = `^[^/:\s]+/[^/:\s]+/[^/:\s]+$`
	bsrDigestPattern = `^[^:\s]+:[0-9a-fA-F]+$`

	// BSRCompatibilitySnapshot identifies a Git snapshot without verified BSR revision equivalence.
	BSRCompatibilitySnapshot = "compatibility_snapshot"
	// BSRExactRevision identifies a Git source proven to match the requested BSR revision.
	BSRExactRevision = "exact"
	// BSRUnresolved records an unmapped BSR dependency skipped during resolution.
	// Imports from it must remain unused or be provided by an explicit Git module.
	BSRUnresolved = "unresolved"
)

var (
	bsrModuleRE = regexp.MustCompile(bsrModulePattern)
	bsrDigestRE = regexp.MustCompile(bsrDigestPattern)
)

// BSRDependency preserves a Buf request and its optional lock pin, relative to the Git checkout.
type BSRDependency struct {
	Module    string `yaml:"module"`
	Reference string `yaml:"reference,omitempty"`
	Commit    string `yaml:"commit,omitempty"`
	Digest    string `yaml:"digest,omitempty"`
	Config    string `yaml:"config"`
}

// BSRResolution records the Git requirement chosen for a BSR dependency,
// or marks an unmapped BSR dependency as unresolved without a Git target.
type BSRResolution struct {
	Dependency BSRDependency `yaml:"dependency"`
	Git        Requirement   `yaml:"git,omitempty"`
	Resolution string        `yaml:"resolution"`
}

// Validate checks the preserved metadata, without verifying BSR content or contacting a registry.
func (dependency BSRDependency) Validate() error {
	_, err := dependency.validate()
	return err
}

func (dependency BSRDependency) validate() ([]string, error) {
	if !bsrModuleRE.MatchString(dependency.Module) {
		return []string{"module"}, fmt.Errorf("invalid BSR module %q", dependency.Module)
	}
	if strings.ContainsAny(dependency.Reference, ": \t\r\n") {
		return []string{"reference"}, fmt.Errorf("invalid BSR reference %q", dependency.Reference)
	}
	if dependency.Commit != "" && (len(dependency.Commit) != 32 || !isHex(dependency.Commit)) {
		return []string{"commit"}, fmt.Errorf("invalid BSR commit %q", dependency.Commit)
	}
	if len(dependency.Reference) == 32 && isHex(dependency.Reference) && dependency.Commit != "" && !strings.EqualFold(dependency.Reference, dependency.Commit) {
		return []string{"commit"}, fmt.Errorf("conflicting BSR commit for %s: requested %s, locked %s", dependency.Module, dependency.Reference, dependency.Commit)
	}
	if dependency.Digest != "" && !bsrDigestRE.MatchString(dependency.Digest) {
		return []string{"digest"}, fmt.Errorf("invalid BSR digest %q", dependency.Digest)
	}
	if !filepath.IsLocal(filepath.FromSlash(dependency.Config)) || path.Clean(dependency.Config) != dependency.Config || strings.Contains(dependency.Config, "\\") {
		return []string{"config"}, fmt.Errorf("invalid BSR config path %q", dependency.Config)
	}
	return nil, nil
}

// Validate checks the preserved BSR metadata and enforces the resolution policy:
// compatibility_snapshot and exact require a pinned Git target; unresolved forbids one.
func (binding BSRResolution) Validate() error {
	_, err := binding.validate()
	return err
}

func (binding BSRResolution) validate() ([]string, error) {
	if path, err := binding.Dependency.validate(); err != nil {
		return append([]string{"dependency"}, path...), fmt.Errorf("Validate: %w", err)
	}
	switch binding.Resolution {
	case BSRUnresolved:
		if binding.Git != (Requirement{}) {
			return []string{"git"}, fmt.Errorf("unresolved BSR binding for %s must not declare a Git target", binding.Dependency.Module)
		}
		return nil, nil
	case BSRCompatibilitySnapshot, BSRExactRevision:
		if binding.Git.Module == "" || binding.Git.Version == "" {
			return []string{"git"}, fmt.Errorf("unpinned BSR Git target for %s", binding.Dependency.Module)
		}
		if err := ValidateModuleVersion(binding.Git.Module, binding.Git.Version); err != nil {
			return []string{"git", "version"}, fmt.Errorf("ValidateModuleVersion: %w", err)
		}
		if !semver.IsValid(binding.Git.Version) && !IsCommitRef(binding.Git.Version) {
			return []string{"git", "version"}, fmt.Errorf("invalid version %q for BSR Git target %s", binding.Git.Version, binding.Git.Module)
		}
		return nil, nil
	default:
		return []string{"resolution"}, fmt.Errorf("invalid BSR resolution %q for %s", binding.Resolution, binding.Dependency.Module)
	}
}
