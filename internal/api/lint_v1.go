package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	iofs "io/fs"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"

	"github.com/urfave/cli/v2"

	"github.com/easyp-tech/easyp/internal/config"
	v1 "github.com/easyp-tech/easyp/internal/config/v1"
	"github.com/easyp-tech/easyp/internal/core"
	"github.com/easyp-tech/easyp/internal/flags"
	"github.com/easyp-tech/easyp/internal/logger"
	"github.com/easyp-tech/easyp/internal/modules"
	policyresolver "github.com/easyp-tech/easyp/internal/policy"
	"github.com/easyp-tech/easyp/internal/rules"
	"github.com/easyp-tech/easyp/internal/sourceview"
	"github.com/easyp-tech/easyp/internal/workspace"
)

func (l Lint) actionV1(ctx *cli.Context, log logger.Logger, configPath, projectRoot, lintRoot string) (retErr error) {
	raw, err := workspace.ReadFile(projectRoot, configPath)
	if err != nil {
		return fmt.Errorf("ReadFile: %w", err)
	}
	_, err = v1.ParsePolicy(bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("ParsePolicy: %w", err)
	}
	searchDir := filepath.Join(lintRoot, ctx.String(flagLintDirectoryPath.Name))
	var files []string
	err = workspace.WalkAt(projectRoot, searchDir, func(path string, entry iofs.DirEntry, walkErr error) error {
		if errors.Is(walkErr, sourceview.ErrNestedRepository) && filepath.Ext(path) == ".proto" && !policySourceExcluded(projectRoot, path) {
			files = append(files, path)
			return nil
		}
		if walkErr != nil {
			return walkErr
		}
		if policySourceExcluded(projectRoot, path) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.IsDir() && filepath.Ext(path) == ".proto" {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("WalkDir: %w", err)
	}
	session := sourceview.NewSession()
	defer func() {
		if err := session.Close(); err != nil {
			log.Error(ctx.Context, "Close", slog.Any("error", err))
		}
	}()
	dirs := newLintDirCache(projectRoot, configPath, session)
	// Import collision checks run while files are linted. A failed check wins
	// over anything that happened after it started, as if it had run in place.
	var collisionChecks backgroundChecks
	defer func() {
		if err := collisionChecks.wait(); err != nil {
			retErr = err
		}
	}()
	var cache modules.Cache
	replacements := newPolicyReplacementSources(ctx.Context, projectRoot, projectRoot, func() (modules.Cache, error) {
		if cache == nil {
			var err error
			cache, err = moduleCache(ctx)
			if err != nil {
				return nil, fmt.Errorf("moduleCache: %w", err)
			}
		}
		return cache, nil
	}, flags.IsFrozen(ctx))
	replacements.readFile = dirs.reader.readFileAt
	if flags.IsFrozen(ctx) {
		relative, err := filepath.Rel(projectRoot, searchDir)
		if err != nil {
			return fmt.Errorf("Rel: %w", err)
		}
		selected, err := selectedPolicyScopes(replacements, relative, true)
		if err != nil {
			return fmt.Errorf("selectedPolicyScopes: %w", err)
		}
		cache, err = moduleCache(ctx)
		if err != nil {
			return fmt.Errorf("moduleCache: %w", err)
		}
		for directory := range selected {
			if _, err := modules.EnsureFrozenSources(ctx.Context, filepath.Join(projectRoot, directory), cache); err != nil {
				return err
			}
		}
	}
	apps := map[v1LintAppKey]*core.Core{}
	batchFiles := make(map[v1LintAppKey][]string)
	var batchOrder []v1LintAppKey
	excludedByPath := make(map[string][]string)
	moduleRoots := map[string]modules.SourceRoots{}
	policyBoundary, err := workspace.Boundary(projectRoot)
	if err != nil {
		return fmt.Errorf("Boundary: %w", err)
	}
	resolver := policyresolver.NewResolver(policyBoundary, func(graphCtx context.Context, moduleDir string) (modules.PolicyGraph, error) {
		if cache == nil {
			var cacheErr error
			cache, cacheErr = moduleCache(ctx)
			if cacheErr != nil {
				return nil, fmt.Errorf("moduleCache: %w", cacheErr)
			}
		}
		return modules.ResolvePolicyGraph(graphCtx, moduleDir, cache, flags.IsFrozen(ctx))
	})
	var issues []core.IssueInfo
	for _, file := range files {
		unselectedReplacement, err := replacements.isUnselectedReplacementSource(searchDir, file)
		if err != nil {
			return fmt.Errorf("isUnselectedReplacementSource: %w", err)
		}
		if unselectedReplacement {
			continue
		}
		moduleDir, err := dirs.moduleDir(filepath.Dir(file))
		if err != nil {
			return fmt.Errorf("findV1PolicyModuleDir: %w", err)
		}
		policy, policyPath, lintersPresence, err := dirs.lintPolicy(filepath.Dir(file))
		if err != nil {
			return fmt.Errorf("resolveV1LintPolicy: %w", err)
		}
		var issuePath string
		if policyPath != "" {
			issuePath, err = filepath.Rel(filepath.Dir(policyPath), file)
			if err != nil {
				return fmt.Errorf("Rel: %w", err)
			}
		}
		excludedLinters, excludeFile, err := policy.Linters.ExclusionsForPath(filepath.ToSlash(issuePath))
		if err != nil {
			return fmt.Errorf("ExclusionsForPath: %w", err)
		}
		if excludeFile {
			continue
		}
		if flags.IsFrozen(ctx) && moduleDir == "" {
			return fmt.Errorf("frozen lint requires protobuf.mod for %s", file)
		}
		appKey := v1LintAppKey{policy: policyPath, moduleDir: moduleDir}
		if _, ok := apps[appKey]; !ok {
			resolved, err := resolver.ResolveLint(ctx.Context, policyresolver.LintInput{
				PolicyPath: policyPath,
				Policy:     policy,
				Presence:   lintersPresence,
				ModuleDir:  moduleDir,
			})
			if err != nil {
				return fmt.Errorf("resolve policy for consuming file %s: %w", file, err)
			}
			lintConfig, err := resolved.Policy.LintConfig()
			if err != nil {
				return fmt.Errorf("LintConfig: %w", err)
			}
			if moduleDir != "" {
				_, module, moduleErr := modules.ReadManifest(moduleDir)
				if moduleErr != nil {
					return fmt.Errorf("ReadManifest: %w", moduleErr)
				}
				lintConfig.PackageDirectoryPrefix = v1PackageDirectoryPrefix(module.Name)
			}
			var importRoots modules.SourceRoots
			if moduleDir != "" {
				roots, known := moduleRoots[moduleDir]
				if !known {
					if cache == nil {
						cache, err = moduleCache(ctx)
						if err != nil {
							return fmt.Errorf("moduleCache: %w", err)
						}
					}
					// Resolving roots may fetch modules, which must not happen
					// after an earlier module failed its check.
					if err := collisionChecks.wait(); err != nil {
						return err
					}
					roots, err = policyImportRootsUnchecked(ctx.Context, cache, moduleDir, flags.IsFrozen(ctx))
					if err != nil {
						return fmt.Errorf("ensureV1PolicyImportRoots: %w", err)
					}
					checked := roots
					collisionChecks.start(func() error {
						if err := modules.CheckSourceCollisions(checked); err != nil {
							return fmt.Errorf("ensureV1PolicyImportRoots: CheckSourceCollisions: %w", err)
						}
						return nil
					})
					moduleRoots[moduleDir] = roots
				}
				importRoots = roots
			}
			app, err := buildCore(log, config.Config{Lint: lintConfig}, importRoots, session)
			if err != nil {
				return fmt.Errorf("buildCore: %w", err)
			}
			apps[appKey] = app
			batchOrder = append(batchOrder, appKey)
		}
		rel, err := filepath.Rel(lintRoot, file)
		if err != nil {
			return fmt.Errorf("Rel: %w", err)
		}
		rel = filepath.ToSlash(rel)
		batchFiles[appKey] = append(batchFiles[appKey], rel)
		excludedByPath[rel] = excludedLinters
	}
	// Keep stateful rules within one effective policy/module, but avoid starting
	// a separate lint run for every file. Named path exclusions remain per file.
	for _, key := range batchOrder {
		fileIssues, err := apps[key].Lint(ctx.Context, newSelectedLintWalker(lintRoot, batchFiles[key]))
		if err != nil {
			return fmt.Errorf("Lint: %w", err)
		}
		for _, issue := range fileIssues {
			if v1IssueRuleExcluded(issue.RuleName, excludedByPath[filepath.ToSlash(issue.Path)]) {
				continue
			}
			if issue.RuleName == "PACKAGE_DIRECTORY_MATCH" && issue.SourceName != "" {
				issue.Path = filepath.ToSlash(issue.SourceName)
			}
			issues = append(issues, issue)
		}
	}
	// Grouping must not reorder user-facing diagnostics between policy subtrees.
	slices.SortStableFunc(issues, func(a, b core.IssueInfo) int {
		return strings.Compare(filepath.ToSlash(a.Path), filepath.ToSlash(b.Path))
	})
	if err := collisionChecks.wait(); err != nil {
		return err
	}
	if len(issues) == 0 {
		return nil
	}
	if err := printIssues(flags.GetFormat(ctx, flags.TextFormat), outputWriter(ctx), issues); err != nil {
		return fmt.Errorf("printIssues: %w", err)
	}
	return ErrHasLintIssue
}

type v1LintAppKey struct {
	policy    string
	moduleDir string
}

func v1PackageDirectoryPrefix(identity string) string {
	logical := filepath.ToSlash(strings.TrimSuffix(identity, "/"))
	if major, err := v1.ModulePathMajor(identity); err == nil && major != "" {
		logical = strings.TrimSuffix(logical, major)
	}
	logical = strings.TrimSuffix(logical, "/")
	if logical == "" {
		return ""
	}
	base := filepath.Base(logical)
	return strings.TrimSuffix(base, ".git")
}

func v1IssueRuleExcluded(name string, selections []string) bool {
	if len(selections) == 0 {
		return false
	}
	if slices.Contains(selections, name) {
		return true
	}
	for _, group := range rules.V1Groups() {
		if slices.Contains(selections, group.Key) && slices.Contains(group.Rules, name) {
			return true
		}
	}
	return false
}

func resolveV1LintPolicy(directory, projectRoot, configPath string) (v1.Policy, string, error) {
	policy, policyPath, _, err := resolveV1LintPolicyDetailed(directory, projectRoot, configPath)
	return policy, policyPath, err
}

func resolveV1LintPolicyDetailed(directory, projectRoot, configPath string) (v1.Policy, string, v1.PolicyPresence, error) {
	return resolveV1LintPolicyWith(readV1PolicyFile, directory, projectRoot, configPath)
}

func resolveV1LintPolicyWith(
	readPolicy func(string) (v1PolicyFile, bool, error), directory, projectRoot, configPath string,
) (v1.Policy, string, v1.PolicyPresence, error) {
	var fallbackFile v1PolicyFile
	var fallbackPath string
	var foundFile bool
	for _, dir := range ancestorDirs(directory, projectRoot) {
		path := v1PolicyPath(dir, projectRoot, configPath)
		file, found, err := readPolicy(path)
		if err != nil {
			return v1.Policy{}, "", v1.PolicyPresence{}, fmt.Errorf("readV1PolicyFile: %w", err)
		}
		if !found {
			continue
		}
		if !foundFile {
			fallbackFile = file
			fallbackPath = path
			foundFile = true
		}
		if file.has("linters") {
			result := v1.Policy{Version: file.policy.Version, Linters: file.policy.Linters}
			if result.Linters.Default == "" {
				result.Linters.Default = "STANDARD"
			}
			return result, path, file.presence, nil
		}
	}
	if !foundFile {
		return v1.Policy{}, "", v1.PolicyPresence{}, fmt.Errorf("no easyp.yaml policy for %s", directory)
	}
	result := v1.Policy{Version: fallbackFile.policy.Version, Linters: fallbackFile.policy.Linters}
	if result.Linters.Default == "" {
		result.Linters.Default = "STANDARD"
	}
	return result, fallbackPath, fallbackFile.presence, nil
}
