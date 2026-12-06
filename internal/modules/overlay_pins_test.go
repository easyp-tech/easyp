package modules

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	v1 "github.com/easyp-tech/easyp/internal/config/v1"
	"github.com/easyp-tech/easyp/internal/sourceview"
)

func marshalOverlayLock(t *testing.T, modules ...v1.LockedModule) string {
	t.Helper()
	raw, err := yaml.Marshal(v1.Lock{Version: "v1", Modules: modules})
	require.NoError(t, err)
	return string(raw)
}

type waveTrackingRepository struct {
	*fakeSource
	modules        map[string]v1.Module
	directories    map[string]string
	installBatches [][]string
	installed      []v1.LockedModule
	installErr     error
	onVerify       func() error
}

func (r *waveTrackingRepository) Install(_ context.Context, lock v1.Lock) error {
	batch := make([]string, 0, len(lock.Modules))
	for _, entry := range lock.Modules {
		batch = append(batch, entry.Source)
	}
	r.installBatches = append(r.installBatches, batch)
	r.installed = append(r.installed, lock.Modules...)
	return r.installErr
}

func (r *waveTrackingRepository) Cached(entry v1.LockedModule) (string, v1.Module, error) {
	return r.directories[entry.Source], r.modules[entry.Source], nil
}

func (r *waveTrackingRepository) VerifyCached(context.Context, v1.Lock) error {
	if r.onVerify != nil {
		return r.onVerify()
	}
	return r.installErr
}

func TestEffectiveGraphReusesReplacementLock(t *testing.T) {
	t.Parallel()
	const remote = "example.com/remote"
	pin := v1.LockedModule{Source: remote, Version: "v1.0.0", Commit: versionlessCommitA, Hash: versionlessHash}
	tests := []struct {
		name       string
		laterLocal bool
	}{
		{name: "local first", laterLocal: false},
		{name: "remote first", laterLocal: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root, cached := t.TempDir(), t.TempDir()
			writeV1GenerateFixture(t, root, "fork/protobuf.mod", "module example.com/local\nrequire "+remote+" v1.0.0\n")
			writeV1GenerateFixture(t, root, "fork/protobuf.lock", marshalOverlayLock(t, pin))
			reqs := []v1.Requirement{{Module: "example.com/local"}, {Module: remote, Version: pin.Version}}
			if tt.laterLocal {
				reqs[0], reqs[1] = reqs[1], reqs[0]
			}
			module := v1.Module{Name: "example.com/app", Requires: reqs, Replaces: []v1.Replacement{{Module: "example.com/local", Target: "fork"}}}
			repo := &overlayTestRepository{fakeSource: &fakeSource{}, trackingCache: &trackingCache{modules: map[string]v1.Module{remote: {Name: remote, Roots: []string{"."}}}, directories: map[string]string{remote: cached}}}
			_, err := EnsureEffectiveGraph(t.Context(), root, module, repo, nil)
			require.NoError(t, err)
			require.Empty(t, repo.calls)
			require.Equal(t, []v1.LockedModule{pin}, repo.installed.Modules)
			require.NoFileExists(t, filepath.Join(root, v1.LockFile))
		})
	}
}

func TestReplacementPinBoundaries(t *testing.T) {
	t.Parallel()
	const remote = "example.com/remote"
	const local = "example.com/local"
	pin := v1.LockedModule{Source: remote, Version: "v1.1.0", Commit: versionlessCommitA, Hash: versionlessHash}
	fetch := errors.New("would resolve a new revision")
	verify := errors.New("snapshot failed hash verification")
	tests := []struct {
		name        string
		version     string
		refresh     bool
		want        error
		wantInstall bool
	}{
		{name: "matching revision must pass hash verification", version: "v1.1.0", refresh: false, want: verify, wantInstall: true},
		{name: "updated local requirement resolves again", version: "v1.2.0", refresh: false, want: fetch, wantInstall: false},
		{name: "lower local requirement does not install stale version", version: "v1.0.0", refresh: false, want: fetch, wantInstall: false},
		{name: "explicit refresh still checks upstream", version: "v1.1.0", refresh: true, want: fetch, wantInstall: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeV1GenerateFixture(t, root, "fork/protobuf.mod", "module "+local+"\nrequire "+remote+" "+tc.version+"\n")
			writeV1GenerateFixture(t, root, "fork/protobuf.lock", marshalOverlayLock(t, pin))
			m := v1.Module{Name: "example.com/app", Requires: []v1.Requirement{{Module: local}}, Replaces: []v1.Replacement{{Module: local, Target: "fork"}}}
			repo := &fakeRepository{fetchErr: fetch, installErr: verify, directory: t.TempDir(), module: v1.Module{Name: remote, Roots: []string{"."}}}
			_, err := ensureEffectiveGraph(t.Context(), root, m, repo, nil, tc.refresh)
			require.ErrorIs(t, err, tc.want)
			require.Equal(t, tc.wantInstall, repo.installed)
		})
	}
}

func TestReplacementLockTransitiveDiamondAndConsumerConstraints(t *testing.T) {
	t.Parallel()
	const (
		local = "example.com/local"
		modA  = "example.com/a"
		modB  = "example.com/b"
		modC  = "example.com/c"
		modD  = "example.com/d"
	)
	pinA := v1.LockedModule{Source: modA, Version: "v1.0.0", Commit: versionlessCommitA, Hash: versionlessHash}
	pinB := v1.LockedModule{Source: modB, Version: "v1.0.0", Commit: versionlessCommitBOld, Hash: versionlessHash}
	pinC := v1.LockedModule{Source: modC, Version: "v1.2.0", Commit: versionlessCommitBNew, Hash: versionlessHash}
	pinD := v1.LockedModule{Source: modD, Version: "v1.0.0", Commit: versionlessCommitANew, Hash: versionlessHash}
	fetchErr := errors.New("fallback to remote fetch")

	tests := []struct {
		name           string
		extraConsumer  []v1.Requirement
		extraLockEntry bool
		wantReuse      bool
	}{
		{name: "diamond transitive graph reuses lock in two waves", wantReuse: true},
		{name: "consumer directly requires exact transitive pin", extraConsumer: []v1.Requirement{{Module: modC, Version: "v1.2.0"}}, wantReuse: true},
		{name: "consumer directly requires lower transitive version", extraConsumer: []v1.Requirement{{Module: modC, Version: "v1.0.0"}}, wantReuse: true},
		{name: "consumer directly requires versionless transitive module", extraConsumer: []v1.Requirement{{Module: modC}}, wantReuse: true},
		{name: "consumer requires higher transitive version falls back", extraConsumer: []v1.Requirement{{Module: modC, Version: "v1.3.0"}}, wantReuse: false},
		{name: "consumer requires extra remote module falls back", extraConsumer: []v1.Requirement{{Module: modD, Version: "v1.0.0"}}, wantReuse: false},
		{name: "unreachable lock entry falls back", extraLockEntry: true, wantReuse: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			dirA, dirB, dirC := t.TempDir(), t.TempDir(), t.TempDir()
			writeV1GenerateFixture(t, root, "fork/protobuf.mod", "module "+local+"\nrequire (\n\t"+modA+" v1.0.0\n\t"+modB+" v1.0.0\n)\n")
			lockEntries := []v1.LockedModule{pinA, pinB, pinC}
			if tt.extraLockEntry {
				lockEntries = append(lockEntries, pinD)
			}
			writeV1GenerateFixture(t, root, "fork/protobuf.lock", marshalOverlayLock(t, lockEntries...))

			reqs := append([]v1.Requirement{{Module: local}}, tt.extraConsumer...)
			mainMod := v1.Module{
				Name:     "example.com/app",
				Requires: reqs,
				Replaces: []v1.Replacement{{Module: local, Target: "fork"}},
			}
			repo := &waveTrackingRepository{
				fakeSource: &fakeSource{errors: map[string]error{
					modA + "@v1.0.0": fetchErr,
					modB + "@v1.0.0": fetchErr,
					modC + "@v1.3.0": fetchErr,
					modD + "@v1.0.0": fetchErr,
				}},
				modules: map[string]v1.Module{
					modA: {Name: modA, Roots: []string{"."}, Requires: []v1.Requirement{{Module: modC, Version: "v1.0.0"}}},
					modB: {Name: modB, Roots: []string{"."}, Requires: []v1.Requirement{{Module: modC, Version: "v1.2.0"}}},
					modC: {Name: modC, Roots: []string{"."}},
				},
				directories: map[string]string{modA: dirA, modB: dirB, modC: dirC},
			}

			graph, err := EnsureEffectiveGraph(t.Context(), root, mainMod, repo, nil)
			if !tt.wantReuse {
				require.ErrorIs(t, err, fetchErr)
				require.NotEmpty(t, repo.calls)
				return
			}
			require.NoError(t, err)
			require.Empty(t, repo.calls)
			require.Len(t, graph.Modules, 4)
			if len(tt.extraConsumer) == 0 {
				require.Equal(t, [][]string{{modA, modB}, {modC}}, repo.installBatches)
			}
			require.NoFileExists(t, filepath.Join(root, v1.LockFile))
		})
	}
}

func TestReplacementLockVersionlessPins(t *testing.T) {
	t.Parallel()
	const (
		local  = "example.com/local"
		remote = "example.com/remote"
	)
	fetchErr := errors.New("fallback to remote head")
	tests := []struct {
		name      string
		pin       v1.LockedModule
		wantReuse bool
	}{
		{
			name:      "commit locked versionless dependency reuses lock",
			pin:       v1.LockedModule{Source: remote, Version: versionlessCommitA, Commit: versionlessCommitA, Hash: versionlessHash},
			wantReuse: true,
		},
		{
			name:      "semver pin is not reused when manifest dropped tag to versionless",
			pin:       v1.LockedModule{Source: remote, Version: "v1.0.0", Commit: versionlessCommitA, Hash: versionlessHash},
			wantReuse: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root, cached := t.TempDir(), t.TempDir()
			writeV1GenerateFixture(t, root, "fork/protobuf.mod", "module "+local+"\nrequire "+remote+"\n")
			writeV1GenerateFixture(t, root, "fork/protobuf.lock", marshalOverlayLock(t, tt.pin))
			mainMod := v1.Module{
				Name:     "example.com/app",
				Requires: []v1.Requirement{{Module: local}},
				Replaces: []v1.Replacement{{Module: local, Target: "fork"}},
			}
			repo := &waveTrackingRepository{
				fakeSource:  &fakeSource{errors: map[string]error{remote + "@": fetchErr}},
				modules:     map[string]v1.Module{remote: {Name: remote, Roots: []string{"."}}},
				directories: map[string]string{remote: cached},
			}
			_, err := EnsureEffectiveGraph(t.Context(), root, mainMod, repo, nil)
			if tt.wantReuse {
				require.NoError(t, err)
				require.Empty(t, repo.calls)
				require.Equal(t, []v1.LockedModule{tt.pin}, repo.installed)
				return
			}
			require.ErrorIs(t, err, fetchErr)
			require.Empty(t, repo.installed)
		})
	}
}

func TestReplacementLockTagAndCommitSoundness(t *testing.T) {
	t.Parallel()
	const (
		local = "example.com/local"
		modA  = "example.com/a"
		modX  = "example.com/x"
	)
	pinA := v1.LockedModule{Source: modA, Version: "v1.0.0", Commit: versionlessCommitBOld, Hash: versionlessHash}
	pinX := v1.LockedModule{Source: modX, Version: "v1.5.0", Commit: versionlessCommitA, Hash: versionlessHash}

	t.Run("lowered tag conflicting with transitive commit falls back and fails", func(t *testing.T) {
		t.Parallel()
		root, dirA, dirX := t.TempDir(), t.TempDir(), t.TempDir()
		writeV1GenerateFixture(t, root, "fork/protobuf.mod", "module "+local+"\nrequire (\n\t"+modA+" v1.0.0\n\t"+modX+" v1.4.0\n)\n")
		writeV1GenerateFixture(t, root, "fork/protobuf.lock", marshalOverlayLock(t, pinA, pinX))
		mainMod := v1.Module{
			Name:     "example.com/app",
			Requires: []v1.Requirement{{Module: local}},
			Replaces: []v1.Replacement{{Module: local, Target: "fork"}},
		}
		depA := v1.Module{Name: modA, Roots: []string{"."}, Requires: []v1.Requirement{{Module: modX, Version: versionlessCommitA}}}
		depX := v1.Module{Name: modX, Roots: []string{"."}}
		repo := &waveTrackingRepository{
			fakeSource: &fakeSource{revisions: map[string]Fetched{
				modA + "@v1.0.0":                {Module: depA, Lock: pinA},
				modX + "@v1.4.0":                {Module: depX, Lock: v1.LockedModule{Source: modX, Version: "v1.4.0", Commit: versionlessCommitBNew, Hash: versionlessHash}},
				modX + "@" + versionlessCommitA: {Module: depX, Lock: v1.LockedModule{Source: modX, Version: versionlessCommitA, Commit: versionlessCommitA, Hash: versionlessHash}},
			}},
			modules:     map[string]v1.Module{modA: depA, modX: depX},
			directories: map[string]string{modA: dirA, modX: dirX},
		}
		_, err := EnsureEffectiveGraph(t.Context(), root, mainMod, repo, nil)
		require.ErrorContains(t, err, "conflicting requirements")
		require.Contains(t, repo.calls, modX+"@v1.4.0")
	})

	t.Run("removed tag leaves commit pin instead of stale tag", func(t *testing.T) {
		t.Parallel()
		root, dirA, dirX := t.TempDir(), t.TempDir(), t.TempDir()
		writeV1GenerateFixture(t, root, "fork/protobuf.mod", "module "+local+"\nrequire "+modA+" v1.0.0\n")
		writeV1GenerateFixture(t, root, "fork/protobuf.lock", marshalOverlayLock(t, pinA, pinX))
		mainMod := v1.Module{
			Name:     "example.com/app",
			Requires: []v1.Requirement{{Module: local}},
			Replaces: []v1.Replacement{{Module: local, Target: "fork"}},
		}
		depA := v1.Module{Name: modA, Roots: []string{"."}, Requires: []v1.Requirement{{Module: modX, Version: versionlessCommitA}}}
		depX := v1.Module{Name: modX, Roots: []string{"."}}
		commitLockX := v1.LockedModule{Source: modX, Version: versionlessCommitA, Commit: versionlessCommitA, Hash: versionlessHash}
		repo := &waveTrackingRepository{
			fakeSource: &fakeSource{revisions: map[string]Fetched{
				modA + "@v1.0.0":                {Module: depA, Lock: pinA},
				modX + "@" + versionlessCommitA: {Module: depX, Lock: commitLockX},
			}},
			modules:     map[string]v1.Module{modA: depA, modX: depX},
			directories: map[string]string{modA: dirA, modX: dirX},
		}
		graph, err := EnsureEffectiveGraph(t.Context(), root, mainMod, repo, nil)
		require.NoError(t, err)
		require.Contains(t, repo.calls, modX+"@"+versionlessCommitA)
		require.Equal(t, []v1.LockedModule{pinA, commitLockX}, graph.remoteLock.Modules)
	})
}

func TestReplacementLockRejectsInvalidVersionStrings(t *testing.T) {
	t.Parallel()
	const (
		local  = "example.com/local"
		modA   = "example.com/a"
		remote = "example.com/remote"
	)
	pinA := v1.LockedModule{Source: modA, Version: "v1.0.0", Commit: versionlessCommitBOld, Hash: versionlessHash}
	pinRemote := v1.LockedModule{Source: remote, Version: "v1.2.0", Commit: versionlessCommitA, Hash: versionlessHash}
	root, dirA, dirRemote := t.TempDir(), t.TempDir(), t.TempDir()
	writeV1GenerateFixture(t, root, "fork/protobuf.mod", "module "+local+"\nrequire (\n\t"+modA+" v1.0.0\n\t"+remote+" main\n)\n")
	writeV1GenerateFixture(t, root, "fork/protobuf.lock", marshalOverlayLock(t, pinA, pinRemote))
	mainMod := v1.Module{
		Name:     "example.com/app",
		Requires: []v1.Requirement{{Module: local}},
		Replaces: []v1.Replacement{{Module: local, Target: "fork"}},
	}
	depA := v1.Module{Name: modA, Roots: []string{"."}, Requires: []v1.Requirement{{Module: remote, Version: "v1.2.0"}}}
	depRemote := v1.Module{Name: remote, Roots: []string{"."}}
	repo := &waveTrackingRepository{
		fakeSource: &fakeSource{revisions: map[string]Fetched{
			modA + "@v1.0.0":   {Module: depA, Lock: pinA},
			remote + "@v1.2.0": {Module: depRemote, Lock: pinRemote},
		}},
		modules:     map[string]v1.Module{modA: depA, remote: depRemote},
		directories: map[string]string{modA: dirA, remote: dirRemote},
	}
	_, err := EnsureEffectiveGraph(t.Context(), root, mainMod, repo, nil)
	require.ErrorContains(t, err, `expected semantic version or full Git commit, got "main"`)
}

func TestReplacementLockFallsBackOnLegacyReplacementWithEasypLock(t *testing.T) {
	t.Parallel()
	const (
		local  = "example.com/legacy"
		remote = "example.com/remote"
	)
	root, cached := t.TempDir(), t.TempDir()
	writeV1GenerateFixture(t, root, "fork/easyp.yaml", "version: v1alpha\ndeps:\n  - "+remote+"@v1.0.0\ngenerate:\n  inputs:\n    - directory:\n        path: proto\n        root: proto\n")
	writeV1GenerateFixture(t, root, "fork/easyp.lock", remote+" v1.0.0 "+versionlessHash+"\n")
	writeV1GenerateFixture(t, root, "fork/proto/legacy.proto", "syntax = \"proto3\";\n")
	mainMod := v1.Module{
		Name:     "example.com/app",
		Requires: []v1.Requirement{{Module: local}},
		Replaces: []v1.Replacement{{Module: local, Target: "fork"}},
	}
	dep := v1.Module{Name: remote, Roots: []string{"."}}
	pin := v1.LockedModule{Source: remote, Version: "v1.0.0", Commit: versionlessCommitA, Hash: versionlessHash}
	repo := &waveTrackingRepository{
		fakeSource:  &fakeSource{revisions: map[string]Fetched{remote + "@v1.0.0": {Module: dep, Lock: pin}}},
		modules:     map[string]v1.Module{remote: dep},
		directories: map[string]string{remote: cached},
	}
	graph, err := EnsureEffectiveGraph(t.Context(), root, mainMod, repo, nil)
	require.NoError(t, err)
	require.NotErrorIs(t, err, v1.ErrLegacyConfiguration)
	require.Equal(t, []string{remote + "@v1.0.0"}, repo.calls)
	require.Len(t, graph.Modules, 2)
}

func TestTidyOverlayObservesReplacementLockChanges(t *testing.T) {
	t.Parallel()
	const (
		local  = "example.com/local"
		remote = "example.com/remote"
	)
	root, cached := t.TempDir(), t.TempDir()
	pin := v1.LockedModule{Source: remote, Version: "v1.0.0", Commit: versionlessCommitA, Hash: versionlessHash}
	writeV1GenerateFixture(t, root, v1.ModuleFile, "module example.com/app\nroots proto\nrequire "+local+"\nreplace "+local+" => fork\n")
	writeV1GenerateFixture(t, root, "proto/app.proto", "syntax = \"proto3\";\nimport \"local.proto\";\n")
	writeV1GenerateFixture(t, root, "fork/protobuf.mod", "module "+local+"\nrequire "+remote+" v1.0.0\n")
	writeV1GenerateFixture(t, root, "fork/protobuf.lock", marshalOverlayLock(t, pin))
	writeV1GenerateFixture(t, root, "fork/local.proto", "syntax = \"proto3\";\nimport \"remote.proto\";\n")
	writeV1GenerateFixture(t, cached, "remote.proto", "syntax = \"proto3\";\n")

	forkLockPath := filepath.Join(root, "fork", v1.LockFile)
	repo := &waveTrackingRepository{
		fakeSource:  &fakeSource{},
		modules:     map[string]v1.Module{remote: {Name: remote, Roots: []string{"."}}},
		directories: map[string]string{remote: cached},
		onVerify: func() error {
			existing, err := os.ReadFile(forkLockPath)
			if err != nil {
				return err
			}
			return os.WriteFile(forkLockPath, append(existing, []byte("# concurrent edit\n")...), 0o644)
		},
	}

	err := Tidy(t.Context(), root, repo)
	require.ErrorIs(t, err, sourceview.ErrChanged)
	require.Empty(t, repo.calls)
}
