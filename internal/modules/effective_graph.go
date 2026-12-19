package modules

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	v1 "github.com/easyp-tech/easyp/internal/config/v1"
)

// EffectiveModule describes source metadata without inventing a local revision.
type EffectiveModule struct {
	Directory string
	Module    v1.Module
	native    bool
}

// EffectiveGraph is an ephemeral selection of local sources and verified remote
// snapshots. It is never serialized to the shared protobuf.lock.
type EffectiveGraph struct {
	Modules map[string]EffectiveModule
	Sources SourceRoots
	// Remote pins remain internal validation evidence, never a replacement lock.
	remoteLock v1.Lock
}

// EnsureEffectiveGraph resolves main-module replacements at every graph depth.
// localPath optionally maps a used replacement into a historical snapshot.
// Unused replacements are neither opened nor acquired.
func EnsureEffectiveGraph(ctx context.Context, root string, module v1.Module, cache Cache, localPath func(string) (string, error)) (EffectiveGraph, error) {
	return ensureEffectiveGraph(ctx, root, module, cache, localPath, false)
}

func ensureEffectiveGraph(ctx context.Context, root string, module v1.Module, cache Cache, localPath func(string) (string, error), refresh bool) (EffectiveGraph, error) {
	return ensureEffectiveGraphWithRoots(ctx, root, module, cache, localPath, refresh, nil)
}

func ensureEffectiveGraphWithRoots(ctx context.Context, root string, module v1.Module, cache Cache, localPath func(string) (string, error), refresh bool, hints map[string][]string) (EffectiveGraph, error) {
	locals := newLocalReplacements(root, module, localPath)
	locals.hints = hints
	return resolveEffectiveGraph(ctx, root, module, cache, locals, refresh)
}

func resolveEffectiveGraph(ctx context.Context, root string, module v1.Module, cache Cache, locals *localReplacements, refresh bool) (EffectiveGraph, error) {
	graph := EffectiveGraph{Modules: make(map[string]EffectiveModule)}
	existing, err := ReadLock(filepath.Join(root, v1.LockFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return graph, fmt.Errorf("ReadLock: %w", err)
	}
	pins := make(map[string]v1.LockedModule, len(existing.Modules))
	for _, entry := range existing.Modules {
		pins[entry.Source] = entry
	}
	remote := &effectiveRemoteSource{cache: cache, pins: pins, refresh: refresh, historical: locals.localPath != nil, modules: make(map[[4]string]cachedEffectiveModule)}
	source, _ := cache.(Source)
	remote.roots = newImportRootSource(source, existing, locals.hints)
	loader := revisionLoader{source: remote, fetched: make(map[string]Fetched), pins: pins, local: locals.lookupRequirement}
	if refresh {
		loader.pins = nil
	}
	var pass resolutionPass
	var reused bool
	if !refresh && locals.localPath == nil && len(existing.Modules) == 0 && len(locals.hints) == 0 {
		pass, reused, err = replacementLockedPass(ctx, module, locals, remote)
		if err != nil {
			return graph, fmt.Errorf("replacementLockedPass: %w", err)
		}
	}
	if !reused {
		pass, err = loader.resolve(ctx, module)
	}
	if err != nil {
		return graph, fmt.Errorf("module %s: %w", module.Name, err)
	}
	pass.lock, err = finalizeEffectiveImportRoots(ctx, pass, locals, remote)
	if err != nil {
		return graph, fmt.Errorf("finalizeEffectiveImportRoots: %w", err)
	}
	graph.remoteLock = pass.lock
	appendModule := func(name string, entry EffectiveModule, locked *v1.LockedModule) error {
		var roots SourceRoots
		var err error
		if locked == nil {
			roots, err = ModuleSources(entry.Directory, entry.Module)
		} else {
			roots, err = cachedModuleSources(entry.Directory, entry.Module, *locked, cache)
		}
		if err != nil {
			return fmt.Errorf("ModuleSources: %s: %w", name, err)
		}
		graph.Modules[name] = entry
		graph.Sources = append(graph.Sources, roots...)
		return nil
	}
	for _, name := range pass.locals {
		if err := appendModule(name, locals.modules[name], nil); err != nil {
			return graph, err
		}
	}
	for _, entry := range pass.lock.Modules {
		selected, err := remote.installed(ctx, entry)
		if err != nil {
			return graph, fmt.Errorf("installed: %w", err)
		}
		if err := appendModule(entry.Source, selected, &entry); err != nil {
			return graph, err
		}
	}
	return graph, nil
}

type effectiveRemoteSource struct {
	cache      Cache
	pins       map[string]v1.LockedModule
	refresh    bool
	historical bool
	modules    map[[4]string]cachedEffectiveModule
	roots      *importRootSource
}

type cachedEffectiveModule struct {
	module EffectiveModule
	bsr    []v1.BSRResolution
	roots  []string
}

func (s *effectiveRemoteSource) Fetch(ctx context.Context, name, version string) (Fetched, error) {
	// Reuse the published identity for this revision. A higher old tag is not
	// an extra requirement and must not override explicit tag/commit constraints.
	// Install verifies hashes even for already cached contents.
	if pin, ok := s.pins[name]; ok && !s.refresh && len(s.roots.hints[name]) == 0 && (version == "" || version == pin.Version || (v1.IsCommitRef(version) && strings.EqualFold(version, pin.Commit))) {
		entry, err := s.installed(ctx, pin)
		if err != nil {
			return Fetched{}, fmt.Errorf("installed: %w", err)
		}
		var commitTime time.Time
		if clock := commitClock(s.cache); clock != nil && v1.IsCommitRef(pin.Commit) && (version == "" || v1.IsCommitRef(version) || v1.IsCommitRef(pin.Version)) {
			commitTime, err = clock.CommitTime(ctx, name, pin.Commit)
			if err != nil {
				return Fetched{}, fmt.Errorf("CommitTime: %w", err)
			}
		}
		return Fetched{Module: entry.Module, Lock: pin, CommitTime: commitTime}, nil
	}
	if s.historical && version == "" {
		return Fetched{}, fmt.Errorf("historical local replacement dependency %s has no locked commit or explicit version; cannot substitute current HEAD for the baseline", name)
	}
	_, ok := s.cache.(Source)
	if !ok {
		return Fetched{}, fmt.Errorf("protobuf.lock does not satisfy %s %s; repository cannot resolve new local-overlay dependencies", name, version)
	}
	fetched, err := s.roots.Fetch(ctx, name, version)
	if err != nil {
		return Fetched{}, fmt.Errorf("Fetch: %w", err)
	}
	return fetched, nil
}

func (s *effectiveRemoteSource) IsCommitAncestor(ctx context.Context, source, ancestor, descendant string) (bool, error) {
	ancestry := commitAncestry(s.cache)
	if ancestry == nil {
		return false, nil
	}
	return ancestry.IsCommitAncestor(ctx, source, ancestor, descendant)
}

func (s *effectiveRemoteSource) installed(ctx context.Context, entry v1.LockedModule) (EffectiveModule, error) {
	key := [4]string{entry.Source, entry.Version, entry.Commit, entry.Hash}
	if selected, ok := s.modules[key]; ok && slices.Equal(selected.bsr, entry.BSR) && slices.Equal(selected.roots, entry.Roots) {
		return selected.module, nil
	}
	if err := s.cache.Install(ctx, v1.Lock{Version: "v1", Modules: []v1.LockedModule{entry}}); err != nil {
		return EffectiveModule{}, fmt.Errorf("Install: %w", err)
	}
	dir, module, err := s.cache.Cached(entry)
	if err != nil {
		return EffectiveModule{}, fmt.Errorf("Cached: %w", err)
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return EffectiveModule{}, fmt.Errorf("Abs: %w", err)
	}
	selected := EffectiveModule{Directory: dir, Module: module}
	s.modules[key] = cachedEffectiveModule{module: selected, bsr: slices.Clone(entry.BSR), roots: slices.Clone(entry.Roots)}
	return selected, nil
}

func (s *effectiveRemoteSource) installWave(ctx context.Context, wave []v1.LockedModule) ([]EffectiveModule, error) {
	var missing []v1.LockedModule
	for _, entry := range wave {
		key := [4]string{entry.Source, entry.Version, entry.Commit, entry.Hash}
		selected, ok := s.modules[key]
		if !ok || !slices.Equal(selected.bsr, entry.BSR) || !slices.Equal(selected.roots, entry.Roots) {
			missing = append(missing, entry)
		}
	}
	if len(missing) > 0 {
		err := s.cache.Install(ctx, v1.Lock{Version: "v1", Modules: missing})
		if err != nil {
			return nil, fmt.Errorf("Install: %w", err)
		}
		for _, entry := range missing {
			dir, module, err := s.cache.Cached(entry)
			if err != nil {
				return nil, fmt.Errorf("Cached: %w", err)
			}
			dir, err = filepath.Abs(dir)
			if err != nil {
				return nil, fmt.Errorf("Abs: %w", err)
			}
			key := [4]string{entry.Source, entry.Version, entry.Commit, entry.Hash}
			s.modules[key] = cachedEffectiveModule{
				module: EffectiveModule{Directory: dir, Module: module},
				bsr:    slices.Clone(entry.BSR),
				roots:  slices.Clone(entry.Roots),
			}
		}
	}
	resolved := make([]EffectiveModule, 0, len(wave))
	for _, entry := range wave {
		key := [4]string{entry.Source, entry.Version, entry.Commit, entry.Hash}
		resolved = append(resolved, s.modules[key].module)
	}
	return resolved, nil
}

func validateLocalOverlay(ctx context.Context, root string, module v1.Module, cache Cache, refresh bool) error {
	return validateLocalOverlayWithRoots(ctx, root, module, cache, refresh, nil)
}

func validateLocalOverlayWithRoots(ctx context.Context, root string, module v1.Module, cache Cache, refresh bool, hints map[string][]string) error {
	graph, err := ensureEffectiveGraphWithRoots(ctx, root, module, cache, nil, refresh, hints)
	if err != nil {
		return fmt.Errorf("ensureEffectiveGraph: %w", err)
	}
	own, err := ModuleSources(root, module)
	if err != nil {
		return fmt.Errorf("ModuleSources: %w", err)
	}
	if err := CheckSourceCollisions(append(own, graph.Sources...)); err != nil {
		return fmt.Errorf("CheckSourceCollisions: %w", err)
	}
	unresolved, err := findUnresolvedV1ImportsWithSources(root, module.Roots, graph.Sources)
	if err != nil {
		return fmt.Errorf("findUnresolvedV1ImportsWithSources: %w", err)
	}
	if len(unresolved) > 0 {
		return fmt.Errorf("module %s: cannot resolve imports %v%s", module.Name, unresolved, formatUnresolvedBSRHint(graph.remoteLock))
	}
	return nil
}
