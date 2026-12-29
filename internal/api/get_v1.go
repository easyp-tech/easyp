package api

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/urfave/cli/v2"
	"golang.org/x/mod/semver"

	"github.com/easyp-tech/easyp/internal/adapters/gitmodules"
	v1 "github.com/easyp-tech/easyp/internal/config/v1"
	"github.com/easyp-tech/easyp/internal/flags"
	"github.com/easyp-tech/easyp/internal/modules"
)

// Get adds one or more direct module requirements and resolves the dependency graph.
type Get struct{}

var _ Handler = Get{}

func (g Get) Command() *cli.Command {
	return &cli.Command{
		Name: "get",
		Flags: []cli.Flag{
			flags.Frozen(),
			&cli.StringSliceFlag{
				Name:  "import-root",
				Usage: "checked dependency import-root directory (Git: repository snapshot; local replace: replacement directory; repeatable)",
			},
		},
		Usage:     "add one or more Git modules and their transitive dependencies",
		ArgsUsage: "<module>[@version|@tag|@commit] ...",
		Action:    g.Action,
	}
}

func (g Get) Action(ctx *cli.Context) error {
	if flags.IsFrozen(ctx) {
		return fmt.Errorf("get is not allowed in frozen mode")
	}
	if ctx.NArg() < 1 {
		return errors.New("get expects at least one module: easyp get <module>[@version|@tag|@commit] [module...]")
	}
	roots := slices.Clone(ctx.StringSlice("import-root"))
	slices.Sort(roots)
	roots = slices.Compact(roots)
	if err := v1.ValidateModuleRoots(roots); err != nil {
		return fmt.Errorf("ValidateModuleRoots: %w", err)
	}
	if len(roots) > 0 && ctx.NArg() > 1 {
		return errors.New("--import-root requires a single module argument")
	}
	args := ctx.Args().Slice()
	requirements := make([]v1.Requirement, 0, len(args))
	seenModules := make(map[string]struct{}, len(args))
	for _, arg := range args {
		requirement, err := parseV1GetRequirement(arg)
		if err != nil {
			return fmt.Errorf("parseV1GetRequirement: %w", err)
		}
		if _, exists := seenModules[requirement.Module]; exists {
			return fmt.Errorf("duplicate module %q in get arguments", requirement.Module)
		}
		seenModules[requirement.Module] = struct{}{}
		requirements = append(requirements, requirement)
	}
	root, err := moduleWorkingDir()
	if err != nil {
		return fmt.Errorf("moduleWorkingDir: %w", err)
	}
	cache, err := moduleCache(ctx)
	if err != nil {
		return fmt.Errorf("moduleCache: %w", err)
	}
	var manifestLoaded bool
	var currentModule v1.Module
	for i := range requirements {
		requirement := &requirements[i]
		if requirement.Version != "" && !semver.IsValid(requirement.Version) && !v1.IsCommitRef(requirement.Version) {
			if !manifestLoaded {
				var readErr error
				_, currentModule, readErr = modules.ReadManifest(root)
				if readErr != nil {
					return fmt.Errorf("ReadManifest: %w", readErr)
				}
				manifestLoaded = true
			}
			if currentModule.Name == requirement.Module {
				return fmt.Errorf("module %s cannot require itself", currentModule.Name)
			}
			commit, resolveErr := cache.ResolveTag(ctx.Context, requirement.Module, requirement.Version)
			if resolveErr != nil {
				return fmt.Errorf("ResolveTag: %w", resolveErr)
			}
			requirement.Version = commit
		}
	}
	if len(requirements) == 1 {
		return modules.GetWithRoots(ctx.Context, root, requirements[0], cache, roots)
	}
	return modules.GetMany(ctx.Context, root, requirements, cache)
}

func parseV1GetRequirement(spec string) (v1.Requirement, error) {
	version := ""
	source := spec
	// The @ in an SSH URL's authority is not a version separator.
	authorityEnd := -1
	if scheme := strings.Index(spec, "://"); scheme >= 0 {
		if slash := strings.Index(spec[scheme+3:], "/"); slash >= 0 {
			authorityEnd = scheme + 3 + slash
		} else {
			authorityEnd = len(spec)
		}
	}
	if at := strings.LastIndex(spec, "@"); at > authorityEnd {
		source, version = spec[:at], spec[at+1:]
		if version == "" || strings.ContainsAny(version, " \t\r\n") {
			return v1.Requirement{}, fmt.Errorf("get %q: expected a version, Git tag or full Git commit after @", spec)
		}
	}
	source = v1.TrimModuleIdentityTrailingSlash(source)
	if strings.HasSuffix(source, "/") || strings.ContainsAny(source, " \t\r\n") {
		return v1.Requirement{}, fmt.Errorf("get %q: invalid module identity", spec)
	}
	if err := gitmodules.ValidateSource(source); err != nil {
		return v1.Requirement{}, fmt.Errorf("get %q: %w", spec, err)
	}
	if _, err := v1.ModulePathMajor(source); err != nil {
		return v1.Requirement{}, fmt.Errorf("ModulePathMajor: %w", err)
	}
	if canonical, ok := v1.NormalizeTagVersion(version); ok {
		version = canonical
	}
	return v1.Requirement{Module: source, Version: version}, nil
}
