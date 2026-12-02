package modules

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	v1 "github.com/easyp-tech/easyp/internal/config/v1"
)

// A consumer of one local module can reuse that module's complete remote
// selection if the consumer adds no constraints of its own. Local source files
// are still live. Edits that change the graph fall back to ordinary resolution.
func replacementLockedPass(ctx context.Context, main v1.Module, locals *localReplacements, remote *effectiveRemoteSource) (resolutionPass, bool, error) {
	var none resolutionPass
	if len(main.Replaces) != 1 || remote.cache == nil {
		return none, false, nil
	}
	name := main.Replaces[0].Module
	if !slices.ContainsFunc(main.Requires, func(r v1.Requirement) bool { return r.Module == name }) {
		return none, false, nil
	}
	module, _, err := locals.lookup(name)
	if err != nil {
		return none, false, fmt.Errorf("lookup: %w", err)
	}
	if !module.RootsFromMetadata || len(module.Replaces) > 0 || len(module.Requires) == 0 {
		return none, false, nil
	}
	for _, r := range main.Requires {
		if r.Module == name {
			if err := v1.ValidateModuleVersion(name, r.Version); err != nil {
				return none, false, err
			}
			continue
		}
		if !slices.Contains(module.Requires, r) {
			return none, false, nil
		}
	}
	lock, err := ReadLock(filepath.Join(locals.modules[name].Directory, v1.LockFile))
	if errors.Is(err, os.ErrNotExist) {
		return none, false, nil
	}
	if err != nil {
		return none, false, fmt.Errorf("ReadLock: %w", err)
	}
	pins := make(map[string]v1.LockedModule, len(lock.Modules))
	for _, p := range lock.Modules {
		pins[p.Source] = p
	}
	seen := make(map[string]bool, len(pins))
	exact := make(map[string]bool, len(pins))
	queue := slices.Clone(module.Requires)
	for len(queue) > 0 {
		r := queue[0]
		queue = queue[1:]
		p, ok := pins[r.Module]
		if !ok || r.Module == name || r.Module == main.Name || !v1RequirementSatisfied(r.Version, p) {
			return none, false, nil
		}
		if r.Version != "" && (r.Version == p.Version || strings.EqualFold(r.Version, p.Commit)) {
			exact[r.Module] = true
		}
		if seen[r.Module] {
			continue
		}
		seen[r.Module] = true
		dep, err := remote.installed(ctx, p)
		if err != nil {
			return none, false, fmt.Errorf("installed: %w", err)
		}
		queue = append(queue, dep.Module.Requires...)
	}
	if len(pins) != len(exact) {
		return none, false, nil
	}
	return resolutionPass{locals: []string{name}, lock: lock}, true, nil
}
