package modules

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"golang.org/x/mod/semver"

	v1 "github.com/easyp-tech/easyp/internal/config/v1"
)

// A consumer of one local native module can reuse that module's complete remote
// selection when the combined requirements are already satisfied and justified
// by its protobuf.lock. Local source files stay live; any graph mismatch falls
// back to ordinary resolution without writing the consumer lock.
func replacementLockedPass(ctx context.Context, main v1.Module, locals *localReplacements, remote *effectiveRemoteSource) (resolutionPass, bool, error) {
	var none resolutionPass
	if len(main.Replaces) != 1 || remote.cache == nil {
		return none, false, nil
	}
	name := main.Replaces[0].Module
	hasReplacedRequire := slices.ContainsFunc(main.Requires, func(r v1.Requirement) bool {
		return r.Module == name
	})
	if !hasReplacedRequire {
		return none, false, nil
	}
	module, _, err := locals.lookup(name)
	if err != nil {
		return none, false, fmt.Errorf("lookup: %w", err)
	}
	entry := locals.modules[name]
	if !entry.native || !module.RootsFromMetadata || len(module.Replaces) > 0 || len(module.Requires) == 0 {
		return none, false, nil
	}
	queue := make([]v1.Requirement, 0, len(main.Requires)+len(module.Requires))
	for _, r := range main.Requires {
		if r.Module == name {
			validateErr := v1.ValidateModuleVersion(name, r.Version)
			if validateErr != nil {
				return none, false, fmt.Errorf("ValidateModuleVersion: %w", validateErr)
			}
			continue
		}
		queue = append(queue, r)
	}
	readLock := locals.readLock
	if readLock == nil {
		readLock = readLocalReplacementLock
	}
	lock, ok, err := readLock(ctx, entry.Directory)
	if err != nil {
		return none, false, fmt.Errorf("readLock: %w", err)
	}
	if !ok || len(lock.Modules) == 0 {
		return none, false, nil
	}
	pins := make(map[string]v1.LockedModule, len(lock.Modules))
	for _, p := range lock.Modules {
		pins[p.Source] = p
	}
	queue = append(queue, module.Requires...)
	requirements := make(map[string]*versionRequirements, len(pins))
	expanded := make(map[string]bool, len(pins))
	for {
		for len(queue) > 0 {
			ctxErr := ctx.Err()
			if ctxErr != nil {
				return none, false, fmt.Errorf("Err: %w", ctxErr)
			}
			r := queue[0]
			queue = queue[1:]
			if !recordOverlayPinRequirement(r, name, main.Name, pins, requirements) {
				return none, false, nil
			}
		}
		var wave []v1.LockedModule
		for _, p := range lock.Modules {
			if expanded[p.Source] {
				continue
			}
			if overlayPinJustified(requirements[p.Source], p) {
				wave = append(wave, p)
			}
		}
		if len(wave) == 0 {
			break
		}
		deps, installErr := remote.installWave(ctx, wave)
		if installErr != nil {
			return none, false, fmt.Errorf("installWave: %w", installErr)
		}
		for index, p := range wave {
			expanded[p.Source] = true
			queue = append(queue, deps[index].Module.Requires...)
		}
	}
	if len(expanded) != len(lock.Modules) {
		return none, false, nil
	}
	for _, p := range lock.Modules {
		if !overlayPinJustified(requirements[p.Source], p) {
			return none, false, nil
		}
	}
	return resolutionPass{locals: []string{name}, lock: lock}, true, nil
}

func recordOverlayPinRequirement(
	r v1.Requirement,
	replacedName string,
	mainName string,
	pins map[string]v1.LockedModule,
	requirements map[string]*versionRequirements,
) bool {
	if r.Module == replacedName || r.Module == mainName {
		return false
	}
	err := v1.ValidateModuleVersion(r.Module, r.Version)
	if err != nil {
		return false
	}
	version := r.Version
	if version != "" && !v1.IsCommitRef(version) && !semver.IsValid(version) {
		return false
	}
	p, ok := pins[r.Module]
	if !ok || !v1RequirementSatisfied(version, p) {
		return false
	}
	req := requirements[r.Module]
	if req == nil {
		req = &versionRequirements{}
		requirements[r.Module] = req
	}
	switch {
	case version == "":
		req.weak = true
	case v1.IsCommitRef(version):
		version = strings.ToLower(version)
		if req.commit != "" && req.commit != version {
			return false
		}
		req.commit = version
	default:
		if req.minimum == "" || semver.Compare(version, req.minimum) > 0 || (semver.Compare(version, req.minimum) == 0 && version > req.minimum) {
			req.minimum = version
		}
	}
	return true
}

func overlayPinJustified(req *versionRequirements, p v1.LockedModule) bool {
	if req == nil {
		return false
	}
	switch {
	case req.minimum != "":
		if p.Version != req.minimum {
			return false
		}
		return req.commit == "" || strings.EqualFold(p.Commit, req.commit)
	case req.commit != "":
		return v1.IsCommitRef(p.Version) && strings.EqualFold(p.Commit, req.commit)
	case req.weak:
		return v1.IsCommitRef(p.Version) && strings.EqualFold(p.Version, p.Commit)
	default:
		return false
	}
}
