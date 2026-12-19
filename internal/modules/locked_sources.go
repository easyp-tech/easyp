package modules

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/mod/semver"

	v1 "github.com/easyp-tech/easyp/internal/config/v1"
	"github.com/easyp-tech/easyp/internal/sourceview"
)

// EnsureLockedSources loads import roots from verified cached modules
// selected by the module's lockfile.
func EnsureLockedSources(ctx context.Context, moduleDir string, module v1.Module, repository Cache) (SourceRoots, error) {
	remoteRequires := RemoteRequirements(module)
	if len(remoteRequires) == 0 {
		return nil, nil
	}
	lock, err := ReadLock(filepath.Join(moduleDir, v1.LockFile))
	if err != nil {
		return nil, fmt.Errorf("read protobuf.lock for module %s; run easyp mod tidy: %w", module.Name, err)
	}
	if err := validateLockedRequirements(ctx, remoteRequires, lock, repository); err != nil {
		return nil, err
	}
	replaced := replacedModules(module)
	remoteLock := v1.Lock{Version: lock.Version}
	for _, entry := range lock.Modules {
		if !replaced[entry.Source] {
			remoteLock.Modules = append(remoteLock.Modules, entry)
		}
	}
	if err := repository.Install(ctx, remoteLock); err != nil {
		return nil, err
	}
	return cachedSources(ctx, lock, replaced, repository)
}

// RemoteRequirements excludes requirements supplied by local replacements.
func RemoteRequirements(module v1.Module) []v1.Requirement {
	return unreplacedRequirements(module.Requires, replacedModules(module))
}

func replacedModules(module v1.Module) map[string]bool {
	replaced := make(map[string]bool, len(module.Replaces))
	for _, replacement := range module.Replaces {
		replaced[replacement.Module] = true
	}
	return replaced
}

func unreplacedRequirements(requirements []v1.Requirement, replaced map[string]bool) []v1.Requirement {
	var remoteRequires []v1.Requirement
	for _, requirement := range requirements {
		if !replaced[requirement.Module] {
			remoteRequires = append(remoteRequires, requirement)
		}
	}
	return remoteRequires
}

// ReadLock parses a lockfile without installing or changing dependencies.
func ReadLock(path string) (v1.Lock, error) {
	raw, err := sourceview.ReadLocal(context.Background(), filepath.Dir(path), filepath.Base(path))
	if errors.Is(err, os.ErrNotExist) {
		if _, legacyErr := os.Stat(filepath.Join(filepath.Dir(path), "easyp.lock")); legacyErr == nil {
			return v1.Lock{}, fmt.Errorf("%w: easyp.lock needs verified conversion, not renaming", v1.ErrLegacyConfiguration)
		}
	}
	if err != nil {
		return v1.Lock{}, fmt.Errorf("ReadFile: %w", err)
	}
	lock, err := v1.ParseLock(bytes.NewReader(raw))
	if err != nil {
		return v1.Lock{}, fmt.Errorf("ParseLock: %w", err)
	}
	return lock, nil
}

// CachedSources reads installed module roots and validates their transitive requirements.
// It does not install or verify cached contents; call Install first.
func CachedSources(lock v1.Lock, repository Cache) (SourceRoots, error) {
	return cachedSources(context.Background(), lock, nil, repository)
}

func cachedSources(ctx context.Context, lock v1.Lock, replaced map[string]bool, repository Cache) (SourceRoots, error) {
	var roots SourceRoots
	for _, entry := range lock.Modules {
		if replaced[entry.Source] {
			continue
		}
		installDir, dependency, err := repository.Cached(entry)
		if err != nil {
			return nil, fmt.Errorf("cached %s: %w", entry.Source, err)
		}
		if err := validateLockedRequirements(ctx, unreplacedRequirements(dependency.Requires, replaced), lock, repository); err != nil {
			return nil, fmt.Errorf("dependency %s: %w", dependency.Name, err)
		}
		dependencyRoots, err := cachedModuleSources(installDir, dependency, entry, repository)
		if err != nil {
			return nil, fmt.Errorf("cachedModuleSources: %w", err)
		}
		roots = append(roots, dependencyRoots...)
	}
	return roots, nil
}

// CommitClock reports the UTC committer date of one full commit.
type CommitClock interface {
	CommitTime(context.Context, string, string) (time.Time, error)
}

// CommitAncestry checks whether ancestor is reachable from descendant by
// walking locally cached commit parent headers without network fetches.
type CommitAncestry interface {
	IsCommitAncestor(ctx context.Context, source, ancestor, descendant string) (bool, error)
}

// ValidateRequirements checks that the lock satisfies every requested version or commit.
func ValidateRequirements(requirements []v1.Requirement, lock v1.Lock) error {
	return validateRequirements(context.Background(), requirements, lock, nil)
}

// ValidateRequirementsWithClock accepts an untagged lock commit whose committer
// date is later than an untagged requirement commit, or equal when cached commit
// parent headers prove the required commit is an ancestor of the locked commit.
func ValidateRequirementsWithClock(ctx context.Context, requirements []v1.Requirement, lock v1.Lock, clock CommitClock) error {
	return validateRequirements(ctx, requirements, lock, clock)
}

func validateLockedRequirements(ctx context.Context, requirements []v1.Requirement, lock v1.Lock, repository any) error {
	return validateRequirements(ctx, requirements, lock, commitClock(repository))
}

func commitClock(repository any) CommitClock {
	clock, _ := repository.(CommitClock)
	return clock
}

func commitAncestry(repository any) CommitAncestry {
	ancestry, _ := repository.(CommitAncestry)
	return ancestry
}

func validateRequirements(ctx context.Context, requirements []v1.Requirement, lock v1.Lock, clock CommitClock) error {
	locked := make(map[string]v1.LockedModule, len(lock.Modules))
	for _, entry := range lock.Modules {
		if err := v1.ValidateModuleVersion(entry.Source, entry.Version); err != nil {
			return fmt.Errorf("ValidateModuleVersion: %w", err)
		}
		if _, duplicate := locked[entry.Source]; duplicate {
			return fmt.Errorf("duplicate locked module %s", entry.Source)
		}
		locked[entry.Source] = entry
	}
	for _, requirement := range requirements {
		if err := v1.ValidateModuleVersion(requirement.Module, requirement.Version); err != nil {
			return fmt.Errorf("ValidateModuleVersion: %w", err)
		}
		entry, ok := locked[requirement.Module]
		if !ok {
			return fmt.Errorf("protobuf.lock does not satisfy %s %s; run easyp mod tidy", requirement.Module, requirement.Version)
		}
		satisfied, err := requirementSatisfied(ctx, requirement.Version, entry, clock)
		if err != nil {
			return fmt.Errorf("requirementSatisfied: %w", err)
		}
		if !satisfied {
			return fmt.Errorf("protobuf.lock does not satisfy %s %s; run easyp mod tidy", requirement.Module, requirement.Version)
		}
	}
	return nil
}

func requirementSatisfied(ctx context.Context, required string, entry v1.LockedModule, clock CommitClock) (bool, error) {
	version := required
	commit := ""
	if v1.IsCommitRef(required) {
		commit = strings.ToLower(required)
		version = commit
	}
	// Migration keeps a legacy pseudo-version visible until its metadata is
	// rewritten. Dated resolution accepts the commit embedded in that form.
	if clock != nil {
		classified, pin, err := classifyRequirementVersion(required)
		if err != nil {
			return false, err
		}
		version, commit = classified, pin
	}
	if v1RequirementSatisfied(version, entry) {
		return true, nil
	}
	if commit == "" || !v1.IsCommitRef(entry.Commit) || !v1.IsCommitRef(entry.Version) {
		return false, nil
	}
	return newerCommitSatisfies(ctx, clock, entry.Source, entry.Commit, commit)
}

func newerCommitSatisfies(ctx context.Context, clock CommitClock, source, locked, required string) (bool, error) {
	if strings.EqualFold(locked, required) {
		return true, nil
	}
	if clock == nil {
		return false, nil
	}
	lockedTime, err := clock.CommitTime(ctx, source, locked)
	if err != nil {
		return false, fmt.Errorf("CommitTime: %w", err)
	}
	requiredTime, err := clock.CommitTime(ctx, source, required)
	if err != nil {
		return false, fmt.Errorf("CommitTime: %w", err)
	}
	if lockedTime.IsZero() || requiredTime.IsZero() {
		return false, fmt.Errorf("module %s commit has no committer date", source)
	}
	if lockedTime.After(requiredTime) {
		return true, nil
	}
	if lockedTime.Before(requiredTime) {
		return false, nil
	}
	// Equal Unix-second committer dates are satisfied only when locally cached
	// commit parent headers prove required is an ancestor of locked.
	ancestry := commitAncestry(clock)
	if ancestry == nil {
		return false, nil
	}
	isAncestor, err := ancestry.IsCommitAncestor(ctx, source, required, locked)
	if err != nil {
		return false, fmt.Errorf("IsCommitAncestor: %w", err)
	}
	return isAncestor, nil
}

func v1RequirementSatisfied(required string, entry v1.LockedModule) bool {
	if required == "" {
		return true
	}
	if v1.IsCommitRef(required) {
		return strings.EqualFold(entry.Commit, required)
	}
	return semver.IsValid(entry.Version) && semver.Compare(entry.Version, required) >= 0
}
