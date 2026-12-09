package gitmodules

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	v1 "github.com/easyp-tech/easyp/internal/config/v1"
	"github.com/easyp-tech/easyp/internal/modules"
)

func (c *Cache) resolveBSRDependencies(ctx context.Context, module v1.Module) (v1.Module, []v1.BSRResolution, error) {
	if len(module.BSRDependencies) == 0 {
		return module, nil, nil
	}
	if c.bsrResolver == nil {
		return v1.Module{}, nil, fmt.Errorf("BSR resolver is not configured for %s", module.Name)
	}
	module.Requires = slices.Clone(module.Requires)
	var bindings []v1.BSRResolution
	resolved := make(map[v1.BSRDependency]v1.BSRResolution)
	for _, dependency := range module.BSRDependencies {
		if err := ctx.Err(); err != nil {
			return v1.Module{}, nil, fmt.Errorf("Err: %w", err)
		}
		// The same request can originate in several workspace configs. Resolve it
		// once, but retain each origin in the parent's lock entry.
		request := dependency
		request.Config = ""
		binding, ok := resolved[request]
		if ok {
			binding.Dependency = dependency
		} else {
			var err error
			binding, err = c.bsrResolver.Resolve(ctx, dependency)
			if err != nil {
				if !errors.Is(err, modules.ErrBSRModuleUnsupported) {
					return v1.Module{}, nil, fmt.Errorf("Resolve: %s: %w", dependency.Config, err)
				}
				if c.logger != nil {
					c.logger.Warn(ctx, "skipping unmapped BSR dependency; imports from this module must be provided by an explicit Git requirement or remain unused",
						slog.String("module", module.Name),
						slog.String("bsr_module", dependency.Module),
						slog.String("bsr_reference", dependency.Reference),
						slog.String("bsr_commit", dependency.Commit),
						slog.String("config", dependency.Config),
					)
				}
				binding = v1.BSRResolution{Dependency: dependency, Resolution: v1.BSRUnresolved}
			}
			if binding.Dependency != dependency {
				return v1.Module{}, nil, fmt.Errorf("BSR resolver changed BSR dependency %s in %s", dependency.Module, dependency.Config)
			}
			if err := binding.Validate(); err != nil {
				return v1.Module{}, nil, fmt.Errorf("Validate: %w", err)
			}
			resolved[request] = binding
		}
		if !slices.Contains(bindings, binding) {
			bindings = append(bindings, binding)
		}
		if binding.Resolution != v1.BSRUnresolved && !slices.Contains(module.Requires, binding.Git) {
			module.Requires = append(module.Requires, binding.Git)
		}
	}
	return module, bindings, nil
}

func restoreBSRDependencies(module v1.Module, bindings []v1.BSRResolution) (v1.Module, error) {
	if len(module.BSRDependencies) > 0 && len(bindings) == 0 {
		return v1.Module{}, fmt.Errorf("%s: protobuf.lock has no BSR bindings; run easyp mod tidy", module.Name)
	}
	if len(bindings) != len(module.BSRDependencies) {
		return v1.Module{}, fmt.Errorf("%s: protobuf.lock BSR metadata does not match the dependency configs; run easyp mod tidy", module.Name)
	}
	byDependency := make(map[v1.BSRDependency]v1.BSRResolution, len(bindings))
	for _, binding := range bindings {
		if err := binding.Validate(); err != nil {
			return v1.Module{}, fmt.Errorf("Validate: %w", err)
		}
		if _, ok := byDependency[binding.Dependency]; ok {
			return v1.Module{}, fmt.Errorf("duplicate BSR binding for %s in %s", binding.Dependency.Module, binding.Dependency.Config)
		}
		byDependency[binding.Dependency] = binding
	}
	module.Requires = slices.Clone(module.Requires)
	for _, dependency := range module.BSRDependencies {
		binding, ok := byDependency[dependency]
		if !ok {
			return v1.Module{}, fmt.Errorf("%s: protobuf.lock BSR metadata for %s in %s does not match the dependency config; run easyp mod tidy", module.Name, dependency.Module, dependency.Config)
		}
		if binding.Resolution != v1.BSRUnresolved && !slices.Contains(module.Requires, binding.Git) {
			module.Requires = append(module.Requires, binding.Git)
		}
	}
	return module, nil
}
