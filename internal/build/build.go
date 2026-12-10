// Package build compiles a producer protobuf module or directory into a
// deterministic FileDescriptorSet without requiring easyp.gen.yaml or plugins.
package build

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/easyp-tech/easyp/internal/compilerbackend"
	v1 "github.com/easyp-tech/easyp/internal/config/v1"
	"github.com/easyp-tech/easyp/internal/core"
	"github.com/easyp-tech/easyp/internal/logger"
	"github.com/easyp-tech/easyp/internal/modules"
	"github.com/easyp-tech/easyp/internal/protosource"
	"github.com/easyp-tech/easyp/internal/sourceview"
	"github.com/easyp-tech/easyp/internal/workspace"
)

// Request configures one producer-level descriptor build.
type Request struct {
	WorkDir           string
	Dir               string
	Frozen            bool
	Paths             []string
	Packages          []string
	ExcludeImports    bool
	ExcludeSourceInfo bool
	ResolveExtensions bool
	Output            string
	Format            Format
	Compression       Compression
}

// Result contains the compiled FileDescriptorSet and compilation metadata.
type Result struct {
	DescriptorSet *descriptorpb.FileDescriptorSet
	Types         compilerbackend.TypeResolver
	Targets       []string
	ModuleDir     string
	ModuleName    string
}

// Build resolves the module sources, validates import collisions, compiles the
// selected proto files, and returns the resulting FileDescriptorSet.
func Build(ctx context.Context, log logger.Logger, cache modules.Cache, req Request) (_ *Result, resultErr error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if log == nil {
		log = logger.NewNop()
	}
	if err := v1.ValidatePathSelectors(req.Paths); err != nil {
		return nil, fmt.Errorf("ValidatePathSelectors: %w", err)
	}
	if err := v1.ValidatePackageSelectors(req.Packages); err != nil {
		return nil, fmt.Errorf("ValidatePackageSelectors: %w", err)
	}

	workDir, err := resolveWorkDir(req.WorkDir)
	if err != nil {
		return nil, fmt.Errorf("resolveWorkDir: %w", err)
	}
	moduleDir, module, hasManifest, err := resolveModule(workDir, req.Dir)
	if err != nil {
		return nil, fmt.Errorf("resolveModule: %w", err)
	}

	var dependencies modules.SourceRoots
	if req.Frozen {
		dependencies, err = modules.EnsureFrozenSources(ctx, moduleDir, cache)
		if err != nil {
			return nil, fmt.Errorf("EnsureFrozenSources: %w", err)
		}
	} else if hasManifest && (len(modules.RemoteRequirements(module)) > 0 || len(module.Replaces) > 0) {
		dependencies, err = modules.EnsureSources(ctx, moduleDir, module, cache)
		if err != nil {
			return nil, fmt.Errorf("EnsureSources: %w", err)
		}
	}

	ownRoots, err := modules.ModuleSources(moduleDir, module)
	if err != nil {
		return nil, fmt.Errorf("ModuleSources: %w", err)
	}
	allRoots := make(modules.SourceRoots, 0, len(ownRoots)+len(dependencies))
	allRoots = append(allRoots, ownRoots...)
	allRoots = append(allRoots, dependencies...)

	if err := modules.CheckSourceCollisions(allRoots); err != nil {
		return nil, fmt.Errorf("CheckSourceCollisions: %w", err)
	}

	session := sourceview.NewSession()
	defer func() {
		closeErr := session.Close()
		if closeErr != nil {
			resultErr = errors.Join(resultErr, fmt.Errorf("Close: %w", closeErr))
		}
	}()

	allowed := allRoots.FileAllowed()
	opener := allRoots.SourceOpenerIn(session, allowed)

	targets, err := selectTargetFiles(ctx, moduleDir, ownRoots, allRoots, opener, req.Paths, req.Packages)
	if err != nil {
		return nil, fmt.Errorf("selectTargetFiles: %w", err)
	}
	if len(targets) == 0 {
		return nil, core.ErrEmptyInputFiles
	}

	log.Debug(ctx, "compiling build targets",
		slog.String("module_dir", moduleDir),
		slog.String("module", module.Name),
		slog.Int("targets", len(targets)),
		slog.Bool("exclude_imports", req.ExcludeImports),
		slog.Bool("exclude_source_info", req.ExcludeSourceInfo),
	)

	compiled, err := compilerbackend.CompileDescriptorSet(ctx, compilerbackend.Request{
		Files:             targets,
		ImportPaths:       allRoots.Paths(),
		Accessor:          opener,
		StandardImports:   true,
		SourceInfo:        !req.ExcludeSourceInfo,
		ResolveExtensions: req.ResolveExtensions,
	})
	if err != nil {
		return nil, fmt.Errorf("CompileDescriptorSet: %w", err)
	}

	files := compiled.Files
	if req.ExcludeImports {
		files = filterTargetDescriptors(compiled.Files, targets)
	}

	return &Result{
		DescriptorSet: &descriptorpb.FileDescriptorSet{File: files},
		Types:         compiled.Types,
		Targets:       targets,
		ModuleDir:     moduleDir,
		ModuleName:    module.Name,
	}, nil
}

func resolveWorkDir(workDir string) (string, error) {
	if workDir == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("Getwd: %w", err)
		}
		workDir = cwd
	}
	abs, err := filepath.Abs(workDir)
	if err != nil {
		return "", fmt.Errorf("Abs: %w", err)
	}
	return abs, nil
}

func resolveModule(workDir, explicitDir string) (string, v1.Module, bool, error) {
	if explicitDir != "" {
		dir := explicitDir
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(workDir, dir)
		}
		dir, err := filepath.Abs(dir)
		if err != nil {
			return "", v1.Module{}, false, fmt.Errorf("Abs: %w", err)
		}
		info, err := os.Stat(dir)
		if err != nil {
			return "", v1.Module{}, false, fmt.Errorf("Stat: %w", err)
		}
		if !info.IsDir() {
			return "", v1.Module{}, false, fmt.Errorf("build target %q is not a directory", dir)
		}
		return loadModuleOrPlainDir(dir)
	}

	boundary, err := workspace.Boundary(workDir)
	if err != nil {
		return "", v1.Module{}, false, fmt.Errorf("Boundary: %w", err)
	}
	manifestPath, err := workspace.FindUp(workDir, boundary, v1.ModuleFile)
	if err != nil {
		return "", v1.Module{}, false, fmt.Errorf("FindUp: %w", err)
	}
	if manifestPath != "" {
		moduleDir := filepath.Dir(manifestPath)
		_, module, err := modules.ReadManifest(moduleDir)
		if err != nil {
			return "", v1.Module{}, false, fmt.Errorf("ReadManifest: %w", err)
		}
		return moduleDir, module, true, nil
	}

	policyPath, err := workspace.FindUp(workDir, boundary, v1.PolicyFile)
	if err != nil {
		return "", v1.Module{}, false, fmt.Errorf("FindUp: %w", err)
	}
	if policyPath != "" {
		raw, readErr := workspace.ReadFileAt(policyPath)
		if readErr == nil && v1.LegacyPolicy(raw) {
			return "", v1.Module{}, false, v1.ErrLegacyConfiguration
		}
	}

	return workDir, v1.Module{Roots: []string{"."}}, false, nil
}

func loadModuleOrPlainDir(dir string) (string, v1.Module, bool, error) {
	_, module, err := modules.ReadManifest(dir)
	if err == nil {
		return dir, module, true, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", v1.Module{}, false, fmt.Errorf("ReadManifest: %w", err)
	}

	raw, readErr := workspace.ReadFile(dir, filepath.Join(dir, v1.PolicyFile))
	if readErr == nil && v1.LegacyPolicy(raw) {
		return "", v1.Module{}, false, v1.ErrLegacyConfiguration
	}

	return dir, v1.Module{Roots: []string{"."}}, false, nil
}

func selectTargetFiles(
	ctx context.Context,
	moduleDir string,
	ownRoots modules.SourceRoots,
	allRoots modules.SourceRoots,
	opener func(string) (io.ReadCloser, error),
	pathSelectors []string,
	packageSelectors []string,
) ([]string, error) {
	pathMatched := make(map[string]bool, len(pathSelectors))
	packageMatched := make(map[string]bool, len(packageSelectors))

	matchesPaths := func(moduleRel string) bool {
		if len(pathSelectors) == 0 {
			return true
		}
		for _, selector := range pathSelectors {
			if v1.PathSelectorMatches(selector, moduleRel) {
				return true
			}
		}
		return false
	}

	seen := make(map[string]bool)
	var targets []string

	for _, root := range ownRoots {
		var filter func(string) bool
		if len(pathSelectors) > 0 {
			filter = func(absPath string) bool {
				rel, err := filepath.Rel(moduleDir, absPath)
				if err != nil {
					return false
				}
				return matchesPaths(filepath.ToSlash(rel))
			}
		}

		err := allRoots.WalkSelected(root, filter, func(absPath string) error {
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("Err: %w", err)
			}
			moduleRel, err := filepath.Rel(moduleDir, absPath)
			if err != nil {
				return fmt.Errorf("Rel: %w", err)
			}
			moduleRel = filepath.ToSlash(moduleRel)
			if !matchesPaths(moduleRel) {
				return nil
			}

			pkgName := ""
			if len(packageSelectors) > 0 {
				raw, err := readSourceBytes(opener, absPath)
				if err != nil {
					return fmt.Errorf("readSourceBytes: %w", err)
				}
				pkgName = protosource.Package(raw)
				if !slices.Contains(packageSelectors, pkgName) {
					return nil
				}
			}

			for _, selector := range pathSelectors {
				if v1.PathSelectorMatches(selector, moduleRel) {
					pathMatched[selector] = true
				}
			}
			if len(packageSelectors) > 0 {
				packageMatched[pkgName] = true
			}

			importPath, err := filepath.Rel(root.Path, absPath)
			if err != nil {
				return fmt.Errorf("Rel: %w", err)
			}
			importPath = filepath.ToSlash(importPath)
			if !seen[importPath] {
				seen[importPath] = true
				targets = append(targets, importPath)
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("WalkSelected: %w", err)
		}
	}

	if unmatched := unmatchedSelectors(pathSelectors, pathMatched); len(unmatched) > 0 {
		return nil, fmt.Errorf("--path did not match any module source files: %s", strings.Join(unmatched, ", "))
	}
	if unmatched := unmatchedSelectors(packageSelectors, packageMatched); len(unmatched) > 0 {
		return nil, fmt.Errorf("--package did not match any module source files: %s", strings.Join(unmatched, ", "))
	}

	slices.Sort(targets)
	return targets, nil
}

func readSourceBytes(opener func(string) (io.ReadCloser, error), path string) (_ []byte, resultErr error) {
	file, err := opener(path)
	if err != nil {
		return nil, fmt.Errorf("opener: %w", err)
	}
	defer func() {
		closeErr := file.Close()
		if closeErr != nil {
			resultErr = errors.Join(resultErr, fmt.Errorf("Close: %w", closeErr))
		}
	}()
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, fmt.Errorf("ReadAll: %w", err)
	}
	return data, nil
}

func unmatchedSelectors(requested []string, matched map[string]bool) []string {
	var unmatched []string
	for _, selector := range requested {
		if !matched[selector] && !slices.Contains(unmatched, selector) {
			unmatched = append(unmatched, selector)
		}
	}
	return unmatched
}

func filterTargetDescriptors(all []*descriptorpb.FileDescriptorProto, targets []string) []*descriptorpb.FileDescriptorProto {
	wanted := make(map[string]bool, len(targets))
	for _, name := range targets {
		wanted[name] = true
	}
	filtered := make([]*descriptorpb.FileDescriptorProto, 0, len(targets))
	for _, file := range all {
		if wanted[file.GetName()] {
			filtered = append(filtered, file)
		}
	}
	return filtered
}
