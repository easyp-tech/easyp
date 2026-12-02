package modules

import (
	"errors"
	v1 "github.com/easyp-tech/easyp/internal/config/v1"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
	"path/filepath"
	"testing"
)

func TestEffectiveGraphReusesReplacementLock(t *testing.T) {
	t.Parallel()
	const remote = "example.com/remote"
	pin := v1.LockedModule{Source: remote, Version: "v1.0.0", Commit: versionlessCommitA, Hash: versionlessHash}
	for _, laterLocal := range []bool{false, true} {
		name := "local first"
		if laterLocal {
			name = "remote first"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root, cached := t.TempDir(), t.TempDir()
			writeV1GenerateFixture(t, root, "fork/protobuf.mod", "module example.com/local\nrequire "+remote+" v1.0.0\n")
			raw, err := yaml.Marshal(v1.Lock{Version: 1, Modules: []v1.LockedModule{pin}})
			require.NoError(t, err)
			writeV1GenerateFixture(t, root, "fork/protobuf.lock", string(raw))
			reqs := []v1.Requirement{{Module: "example.com/local"}, {Module: remote, Version: pin.Version}}
			if laterLocal {
				reqs[0], reqs[1] = reqs[1], reqs[0]
			}
			module := v1.Module{Name: "example.com/app", Requires: reqs, Replaces: []v1.Replacement{{Module: "example.com/local", Target: "fork"}}}
			repo := &overlayTestRepository{fakeSource: &fakeSource{}, trackingCache: &trackingCache{modules: map[string]v1.Module{remote: {Name: remote, Roots: []string{"."}}}, directories: map[string]string{remote: cached}}}
			_, err = EnsureEffectiveGraph(t.Context(), root, module, repo, nil)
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
	for _, tc := range []struct {
		name, version string
		refresh       bool
		want          error
	}{
		{"matching revision must pass hash verification", "v1.1.0", false, verify},
		{"updated local requirement resolves again", "v1.2.0", false, fetch},
		{"lower local requirement does not silently keep old version", "v1.0.0", false, fetch},
		{"explicit refresh still checks upstream", "v1.1.0", true, fetch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeV1GenerateFixture(t, root, "fork/protobuf.mod", "module "+local+"\nrequire "+remote+" "+tc.version+"\n")
			raw, err := yaml.Marshal(v1.Lock{Version: 1, Modules: []v1.LockedModule{pin}})
			require.NoError(t, err)
			writeV1GenerateFixture(t, root, "fork/protobuf.lock", string(raw))
			m := v1.Module{Name: "example.com/app", Requires: []v1.Requirement{{Module: local}}, Replaces: []v1.Replacement{{Module: local, Target: "fork"}}}
			repo := &fakeRepository{fetchErr: fetch, directory: t.TempDir(), module: v1.Module{Name: remote, Roots: []string{"."}}}
			if errors.Is(tc.want, verify) {
				repo.installErr = verify
			}
			_, err = ensureEffectiveGraph(t.Context(), root, m, repo, nil, tc.refresh)
			require.ErrorIs(t, err, tc.want)
		})
	}
}
