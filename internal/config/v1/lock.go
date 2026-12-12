package v1

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/mod/semver"
)

// LockVersion is the supported protobuf.lock format version.
const LockVersion = "v1"

// Lock is the v1 protobuf.lock document for one protobuf module.
type Lock struct {
	Version string         `yaml:"version"`
	Modules []LockedModule `yaml:"modules"`
}

// LockedModule identifies one exact Git dependency in protobuf.lock.
type LockedModule struct {
	Source  string          `yaml:"source"`
	Version string          `yaml:"version"`
	Commit  string          `yaml:"commit"`
	Hash    string          `yaml:"hash"`
	Roots   []string        `yaml:"roots,omitempty"`
	BSR     []BSRResolution `yaml:"bsr,omitempty"`
}

// Validate checks an in-memory lock without serializing it back to YAML.
// The schema keyword uses the same module checks at the parsing boundary.
func (lock Lock) Validate() error {
	if lock.Version != LockVersion {
		return fmt.Errorf("unsupported protobuf.lock version %q", lock.Version)
	}
	seen := make(map[string]struct{}, len(lock.Modules))
	for _, entry := range lock.Modules {
		if err := validateUniqueSource(seen, entry.Source); err != nil {
			return err
		}
		if _, err := entry.validate(); err != nil {
			return err
		}
	}
	return nil
}

// validateUniqueSource enforces a collection invariant separately from the
// validation of an individual module.
func validateUniqueSource(seen map[string]struct{}, source string) error {
	if source == "" {
		return nil
	}
	if _, exists := seen[source]; exists {
		return fmt.Errorf("duplicate locked module %s", source)
	}
	seen[source] = struct{}{}
	return nil
}

// validate returns the first invalid field of an individual module.
func (entry LockedModule) validate() ([]string, error) {
	switch {
	case entry.Source == "":
		return []string{"source"}, fmt.Errorf("incomplete lock entry for %q", entry.Source)
	case entry.Commit == "":
		return []string{"commit"}, fmt.Errorf("incomplete lock entry for %q", entry.Source)
	case entry.Hash == "":
		return []string{"hash"}, fmt.Errorf("incomplete lock entry for %q", entry.Source)
	}
	if index, err := validateModuleRoots(entry.Roots); err != nil {
		return []string{"roots", strconv.Itoa(index)}, fmt.Errorf("ValidateModuleRoots: %s: %w", entry.Source, err)
	}
	if err := ValidateModuleVersion(entry.Source, entry.Version); err != nil {
		return []string{"version"}, fmt.Errorf("ValidateModuleVersion: %w", err)
	}
	if !semver.IsValid(entry.Version) && !IsCommitRef(entry.Version) {
		return []string{"version"}, fmt.Errorf("%s: invalid locked version %q", entry.Source, entry.Version)
	}
	if !IsCommitRef(entry.Commit) {
		return []string{"commit"}, fmt.Errorf("%s: invalid commit %q", entry.Source, entry.Commit)
	}
	if IsCommitRef(entry.Version) && !strings.EqualFold(entry.Version, entry.Commit) {
		return []string{"commit"}, fmt.Errorf("%s: pinned version %q differs from commit %q", entry.Source, entry.Version, entry.Commit)
	}
	if !strings.HasPrefix(entry.Hash, "h1:") {
		return []string{"hash"}, fmt.Errorf("%s: invalid content hash %q", entry.Source, entry.Hash)
	}
	digest, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(entry.Hash, "h1:"))
	if err != nil || len(digest) != 32 {
		return []string{"hash"}, fmt.Errorf("%s: invalid content hash %q", entry.Source, entry.Hash)
	}
	origins := make(map[[2]string]bool, len(entry.BSR))
	for index, binding := range entry.BSR {
		prefix := []string{"bsr", strconv.Itoa(index)}
		if path, err := binding.validate(); err != nil {
			return append(prefix, path...), fmt.Errorf("Validate: %s: %w", entry.Source, err)
		}
		origin := [2]string{binding.Dependency.Config, binding.Dependency.Module}
		if origins[origin] {
			return append(prefix, "dependency"), fmt.Errorf("duplicate BSR binding for %s in %s", binding.Dependency.Module, binding.Dependency.Config)
		}
		origins[origin] = true
	}
	return nil, nil
}

// ValidateModuleRoots checks canonical portable module-relative directory names.
// Empty selections are omitted from the lock; duplicate directories are invalid.
func ValidateModuleRoots(roots []string) error {
	_, err := validateModuleRoots(roots)
	return err
}

func validateModuleRoots(roots []string) (int, error) {
	seen := make(map[string]bool, len(roots))
	for index, root := range roots {
		if !utf8.ValidString(root) || !pathSelector.MatchString(root) {
			return index, fmt.Errorf("roots[%d]: %q is not a canonical portable module-relative directory path", index, root)
		}
		if seen[root] {
			return index, fmt.Errorf("roots[%d]: duplicate directory %q", index, root)
		}
		seen[root] = true
	}
	return -1, nil
}

func isHex(value string) bool {
	_, err := hex.DecodeString(value)
	return err == nil
}

// IsCommitRef reports whether value is an unambiguous full Git commit hash.
func IsCommitRef(value string) bool {
	return (len(value) == 40 || len(value) == 64) && isHex(value)
}
