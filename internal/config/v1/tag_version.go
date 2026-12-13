package v1

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

// fullSemverTag is a three-component Go tag, including prerelease or build
// metadata. Semantic import compatibility markers are not Git tag names.
var fullSemverTag = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(?:[-+].*)?$`)

// legacyPseudoTag is a v0 pseudo-version. Callers convert it to a commit
// before tag canonicalization.
var legacyPseudoTag = regexp.MustCompile(`^v0\.0\.0-([0-9]{14})-([0-9a-fA-F]+)$`)

// numericSemverTag is the same shape without the required v prefix.
var numericSemverTag = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:[-+].*)?$`)

// NormalizeTagVersion returns the canonical Go semantic version for a Git tag.
// A v-prefixed major.minor.patch tag is unchanged. A numeric tag such as
// 0.0.326 becomes v0.0.326 when that form is a valid semantic version.
// The +incompatible build, branches, short versions, and pseudo-versions are
// not rewritten here.
func NormalizeTagVersion(value string) (string, bool) {
	if canonical, ok := canonicalSemverTag(value); ok {
		return canonical, true
	}
	if !numericSemverTag.MatchString(value) {
		return "", false
	}
	return canonicalSemverTag("v" + value)
}

func canonicalSemverTag(value string) (string, bool) {
	if legacyPseudoTag.MatchString(value) {
		return "", false
	}
	if semver.IsValid(value) && fullSemverTag.MatchString(value) && semver.Build(value) != "+incompatible" {
		return value, true
	}
	return "", false
}

// CommitPin returns the full Git commit named by a hash or a legacy v0
// pseudo-version. A semantic tag, branch, or other ref returns an empty commit.
// A pseudo-version whose timestamp is not a real UTC time, or whose suffix is
// not a full commit, returns an error.
func CommitPin(value string) (string, error) {
	if IsCommitRef(value) {
		return strings.ToLower(value), nil
	}
	match := legacyPseudoTag.FindStringSubmatch(value)
	if match == nil {
		return "", nil
	}
	if _, err := time.Parse("20060102150405", match[1]); err != nil {
		return "", fmt.Errorf("Parse: %w", err)
	}
	if !IsCommitRef(match[2]) {
		return "", fmt.Errorf("legacy pseudo-version %q requires a full Git commit", value)
	}
	return strings.ToLower(match[2]), nil
}
