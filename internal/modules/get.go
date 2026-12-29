package modules

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	v1 "github.com/easyp-tech/easyp/internal/config/v1"
)

// Get adds or promotes one direct requirement. In published mode it also records
// resolved transitives; local overlay mode preserves the shared lock.
func Get(ctx context.Context, root string, requirement v1.Requirement, repository Repository) error {
	return GetWithRoots(ctx, root, requirement, repository, nil)
}

// GetMany adds or promotes one or more direct requirements atomically in a
// single resolution pass. In published mode it also records resolved
// transitives; local overlay mode preserves the shared lock.
func GetMany(ctx context.Context, root string, requirements []v1.Requirement, repository Repository) error {
	return getRequirementsWithRoots(ctx, root, requirements, repository, nil)
}

// GetWithRoots verifies explicit import roots for the requested dependency before
// recording it. Roots are dependency-relative and replace an earlier fallback.
func GetWithRoots(ctx context.Context, root string, requirement v1.Requirement, repository Repository, roots []string) error {
	canonicalRoots, err := canonicalImportRootHints(roots)
	if err != nil {
		return fmt.Errorf("canonicalImportRootHints: %w", err)
	}
	return getRequirementsWithRoots(ctx, root, []v1.Requirement{requirement}, repository, map[string][]string{requirement.Module: canonicalRoots})
}

func getRequirementsWithRoots(ctx context.Context, root string, requirements []v1.Requirement, repository Repository, hints map[string][]string) error {
	if len(requirements) == 0 {
		return errors.New("at least one module requirement is required")
	}
	original, module, err := ReadManifest(root)
	if err != nil {
		return fmt.Errorf("ReadManifest: %w", err)
	}
	for _, requirement := range requirements {
		if module.Name == requirement.Module {
			return fmt.Errorf("module %s cannot require itself", module.Name)
		}
	}
	updated := original
	for _, requirement := range requirements {
		var addErr error
		updated, addErr = addDirectV1Requirement(updated, requirement)
		if addErr != nil {
			return fmt.Errorf("addDirectV1Requirement: %w", addErr)
		}
	}
	updatedModule, err := v1.ParseModule(bytes.NewReader(updated))
	if err != nil {
		return fmt.Errorf("ParseModule: %w", err)
	}
	if len(updatedModule.Replaces) > 0 {
		if err := validateLocalOverlayWithRoots(ctx, root, updatedModule, repository, false, hints); err != nil {
			return err
		}
		if bytes.Equal(original, updated) {
			return nil
		}
		return writeV1Manifest(root, updated)
	}
	updatedModule = directV1Module(updated, updatedModule)
	existing, err := ReadLock(filepath.Join(root, v1.LockFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("ReadLock: %w", err)
	}
	lock, err := resolveV1LockWithRoots(ctx, root, updatedModule, existing, repository, true, hints)
	if err != nil {
		if strings.Contains(err.Error(), "cannot resolve imports") {
			return fmt.Errorf("resolveV1LockWithPins: %w (pass all required modules together with 'easyp get <mod1> <mod2> ...' or declare them in protobuf.mod and run 'easyp mod tidy')", err)
		}
		return fmt.Errorf("resolveV1LockWithPins: %w", err)
	}
	versions, err := manifestRequirementVersions(lock, repository)
	if err != nil {
		return fmt.Errorf("manifestRequirementVersions: %w", err)
	}
	updated = syncV1IndirectRequirements(updated, updatedModule, lock, versions)
	return writeV1ResolvedFiles(root, original, updated, lock)
}

// addDirectV1Requirement changes one requirement while preserving the rest of
// the manifest. A repeated get leaves an existing version in place unless the
// user explicitly requests another one.
func addDirectV1Requirement(original []byte, target v1.Requirement) ([]byte, error) {
	lines := strings.Split(string(original), "\n")
	found := false
	for _, line := range parseV1RequirementLines(lines) {
		if line.module != target.Module {
			continue
		}
		if found {
			return nil, fmt.Errorf("protobuf.mod: duplicate require %s", target.Module)
		}
		found = true
		if target.Version != "" {
			line = line.withVersion(target.Version)
		}
		lines[line.index] = line.direct().String()
	}
	if found {
		return []byte(strings.Join(lines, "\n")), nil
	}
	return appendV1Requirements(original, []v1ManifestRequirement{{Requirement: target}}), nil
}

func syncV1IndirectRequirements(original []byte, module v1.Module, lock v1.Lock, versions map[string]string) []byte {
	lines := strings.Split(string(original), "\n")
	indirect := make(map[string]v1RequirementLine)
	for _, line := range parseV1RequirementLines(lines) {
		if line.indirect() {
			indirect[line.module] = line
		}
	}

	direct := make(map[string]bool, len(module.Requires))
	for _, requirement := range module.Requires {
		direct[requirement.Module] = true
	}

	var additions []v1ManifestRequirement
	for _, entry := range lock.Modules {
		if direct[entry.Source] {
			delete(indirect, entry.Source)
			continue
		}
		if line, ok := indirect[entry.Source]; ok {
			line = line.withVersion(versions[entry.Source])
			lines[line.index] = line.String()
			delete(indirect, entry.Source)
			continue
		}
		additions = append(additions, v1ManifestRequirement{
			Requirement: v1.Requirement{Module: entry.Source, Version: versions[entry.Source]},
			indirect:    true,
		})
	}

	if len(indirect) > 0 {
		stale := make(map[int]bool, len(indirect))
		for _, line := range indirect {
			stale[line.index] = true
		}
		kept := make([]string, 0, len(lines)-len(stale))
		for index, line := range lines {
			if !stale[index] {
				kept = append(kept, line)
			}
		}
		lines = kept
	}

	return appendV1Requirements([]byte(strings.Join(lines, "\n")), additions)
}
