package modules

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	v1 "github.com/easyp-tech/easyp/internal/config/v1"
)

func TestValidateRequirementsCommitDate(t *testing.T) {
	t.Parallel()
	older := strings.Repeat("a", 40)
	newer := strings.Repeat("b", 40)
	sameSecondChild := strings.Repeat("c", 40)
	sameSecondSibling := strings.Repeat("d", 40)
	hash := "h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	baseClock := commitTimeClock{times: map[string]time.Time{
		"example.com/dep@" + older:             time.Unix(1, 0).UTC(),
		"example.com/dep@" + newer:             time.Unix(2, 0).UTC(),
		"example.com/dep@" + sameSecondChild:   time.Unix(2, 0).UTC(),
		"example.com/dep@" + sameSecondSibling: time.Unix(2, 0).UTC(),
	}}
	ancestryClock := commitAncestryClock{
		commitTimeClock: baseClock,
		parents: map[string][]string{
			"example.com/dep@" + sameSecondChild: {newer},
		},
	}
	tests := []struct {
		name     string
		required string
		entry    v1.LockedModule
		clock    CommitClock
		wantErr  string
	}{
		{
			name:     "newer_lock_satisfies_older_commit",
			required: older,
			entry:    v1.LockedModule{Source: "example.com/dep", Version: newer, Commit: newer, Hash: hash},
			clock:    baseClock,
		},
		{
			name:     "newer_lock_satisfies_older_pseudo",
			required: "v0.0.0-20260829113941-" + older,
			entry:    v1.LockedModule{Source: "example.com/dep", Version: newer, Commit: newer, Hash: hash},
			clock:    baseClock,
		},
		{
			name:     "older_lock_rejects_newer_commit",
			required: newer,
			entry:    v1.LockedModule{Source: "example.com/dep", Version: older, Commit: older, Hash: hash},
			clock:    baseClock,
			wantErr:  "does not satisfy",
		},
		{
			name:     "equal_timestamp_without_ancestry_rejected",
			required: newer,
			entry:    v1.LockedModule{Source: "example.com/dep", Version: sameSecondChild, Commit: sameSecondChild, Hash: hash},
			clock:    baseClock,
			wantErr:  "does not satisfy",
		},
		{
			name:     "equal_timestamp_unrelated_sibling_rejected",
			required: newer,
			entry:    v1.LockedModule{Source: "example.com/dep", Version: sameSecondSibling, Commit: sameSecondSibling, Hash: hash},
			clock:    ancestryClock,
			wantErr:  "does not satisfy",
		},
		{
			name:     "equal_timestamp_descendant_accepted",
			required: newer,
			entry:    v1.LockedModule{Source: "example.com/dep", Version: sameSecondChild, Commit: sameSecondChild, Hash: hash},
			clock:    ancestryClock,
		},
		{
			name:     "equal_timestamp_ancestor_rejected",
			required: sameSecondChild,
			entry:    v1.LockedModule{Source: "example.com/dep", Version: newer, Commit: newer, Hash: hash},
			clock:    ancestryClock,
			wantErr:  "does not satisfy",
		},
		{
			name:     "tag_does_not_satisfy_a_different_commit",
			required: newer,
			entry:    v1.LockedModule{Source: "example.com/dep", Version: "v1.2.3", Commit: older, Hash: hash},
			clock:    baseClock,
			wantErr:  "does not satisfy",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			requirements := []v1.Requirement{{Module: "example.com/dep", Version: tt.required}}
			lock := v1.Lock{Version: "v1", Modules: []v1.LockedModule{tt.entry}}
			err := ValidateRequirementsWithClock(t.Context(), requirements, lock, tt.clock)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestResolvePolicyGraphUsesCommitClock(t *testing.T) {
	t.Parallel()
	root, dirA, dirB := t.TempDir(), t.TempDir(), t.TempDir()
	const modA = "example.test/policies"
	const modB = "example.test/base"
	older := strings.Repeat("a", 40)
	newer := strings.Repeat("b", 40)
	parentPolicyWrite(t, filepath.Join(root, v1.ModuleFile), "module example.test/client\nrequire (\n\t"+modA+" "+older+"\n\t"+modB+" "+newer+"\n)\n")
	parentPolicyWrite(t, filepath.Join(dirA, v1.ModuleFile), "module "+modA+"\nrequire "+modB+" "+older+"\n")
	parentPolicyWrite(t, filepath.Join(dirB, v1.ModuleFile), "module "+modB+"\n")
	pinA := v1.LockedModule{Source: modA, Version: older, Commit: older, Hash: "h1:" + strings.Repeat("A", 43) + "="}
	pinB := v1.LockedModule{Source: modB, Version: newer, Commit: newer, Hash: "h1:" + strings.Repeat("A", 43) + "="}
	parentPolicyLock(t, root, pinA, pinB)
	cache := &clockedPolicyCache{
		parentPolicyCache: parentPolicyCache{entries: map[string]EffectiveModule{
			modA: {Directory: dirA, Module: v1.Module{Name: modA, Roots: []string{"."}, Requires: []v1.Requirement{{Module: modB, Version: older}}}},
			modB: {Directory: dirB, Module: v1.Module{Name: modB, Roots: []string{"."}}},
		}},
		clock: commitTimeClock{times: map[string]time.Time{
			modB + "@" + older: time.Unix(1, 0).UTC(),
			modB + "@" + newer: time.Unix(2, 0).UTC(),
		}},
	}
	got, err := ResolvePolicyGraph(t.Context(), root, cache, true)
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, dirA, got[modA].Directory)
	assert.Equal(t, dirB, got[modB].Directory)
}

func TestUpdatePreservesPseudoVersionPin(t *testing.T) {
	t.Parallel()
	commit := strings.Repeat("a", 40)
	pseudo := "v0.0.0-20260829113941-" + commit
	root := t.TempDir()
	cacheDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(cacheDir, "dep.proto"), []byte("syntax = \"proto3\";\n"), 0o644))
	manifest := "module example.com/app\nrequire example.com/dep " + pseudo + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, v1.ModuleFile), []byte(manifest), 0o600))
	repo := &pseudoUpdateRepo{
		cacheDir: cacheDir,
		commit:   commit,
		versions: []string{"v0.1.0", "v0.2.0"},
	}

	require.NoError(t, Update(t.Context(), root, repo))
	assert.False(t, repo.versionsQueried, "pseudo-version commit pin must not query tags or upgrade as a prerelease")
	updated, err := os.ReadFile(filepath.Join(root, v1.ModuleFile))
	require.NoError(t, err)
	assert.Contains(t, string(updated), "require example.com/dep "+pseudo+"\n")
}

func TestOverlayPinJustifiedRejectsUnrequestedAndEqualCommits(t *testing.T) {
	t.Parallel()
	older := strings.Repeat("a", 40)
	newer := strings.Repeat("b", 40)
	sameChild := strings.Repeat("c", 40)
	sameSibling := strings.Repeat("d", 40)
	hash := "h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	clock := commitAncestryClock{
		commitTimeClock: commitTimeClock{times: map[string]time.Time{
			"example.com/dep@" + older:       time.Unix(1, 0).UTC(),
			"example.com/dep@" + newer:       time.Unix(2, 0).UTC(),
			"example.com/dep@" + sameChild:   time.Unix(2, 0).UTC(),
			"example.com/dep@" + sameSibling: time.Unix(2, 0).UTC(),
		}},
		parents: map[string][]string{
			"example.com/dep@" + sameChild: {newer},
		},
	}
	pin := func(commit string) v1.LockedModule {
		return v1.LockedModule{Source: "example.com/dep", Version: commit, Commit: commit, Hash: hash}
	}
	assert.False(t, overlayPinJustified(t.Context(), &versionRequirements{commits: []string{older}}, pin(newer), clock), "unrequested newer commit without weak requirement must not be justified")
	assert.True(t, overlayPinJustified(t.Context(), &versionRequirements{commits: []string{older}, weak: true}, pin(newer), clock), "newer lock pin with weak requirement is justified")
	assert.True(t, overlayPinJustified(t.Context(), &versionRequirements{commits: []string{older, newer}}, pin(newer), clock), "requested newer commit is justified")
	assert.False(t, overlayPinJustified(t.Context(), &versionRequirements{commits: []string{newer, sameSibling}}, pin(sameSibling), clock), "equal-timestamp unrelated commit must not be justified")
	assert.True(t, overlayPinJustified(t.Context(), &versionRequirements{commits: []string{newer, sameChild}}, pin(sameChild), clock), "equal-timestamp descendant commit is justified")
}

func TestEffectiveRemoteSourceReusePropagatesCommitTime(t *testing.T) {
	t.Parallel()
	const (
		local  = "example.com/local"
		shared = "example.com/shared"
	)
	older := strings.Repeat("a", 40)
	newer := strings.Repeat("b", 40)
	hash := "h1:47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU="
	root, dirOld, dirNew := t.TempDir(), t.TempDir(), t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dirOld, "shared.proto"), []byte("syntax = \"proto3\";\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dirNew, "shared.proto"), []byte("syntax = \"proto3\";\n"), 0o644))
	writeV1GenerateFixture(t, root, "fork/protobuf.mod", "module "+local+"\nrequire "+shared+" "+newer+"\n")
	writeV1GenerateFixture(t, root, "fork/local.proto", "syntax = \"proto3\";\n")
	pinOld := v1.LockedModule{Source: shared, Version: older, Commit: older, Hash: hash}
	pinNew := v1.LockedModule{Source: shared, Version: newer, Commit: newer, Hash: hash}
	rawLock, err := yaml.Marshal(v1.Lock{Version: "v1", Modules: []v1.LockedModule{pinOld}})
	require.NoError(t, err)
	writeV1GenerateFixture(t, root, v1.LockFile, string(rawLock))

	mainMod := v1.Module{
		Name:     "example.com/app",
		Requires: []v1.Requirement{{Module: shared, Version: older}, {Module: local}},
		Replaces: []v1.Replacement{{Module: local, Target: "fork"}},
	}
	repo := &clockedOverlayRepo{
		fakeSource: &fakeSource{revisions: map[string]Fetched{
			shared + "@" + newer: {
				Module:     v1.Module{Name: shared, Roots: []string{"."}},
				Lock:       pinNew,
				CommitTime: time.Unix(2, 0).UTC(),
			},
		}},
		dirs: map[string]string{older: dirOld, newer: dirNew},
		clock: commitTimeClock{times: map[string]time.Time{
			shared + "@" + older: time.Unix(1, 0).UTC(),
			shared + "@" + newer: time.Unix(2, 0).UTC(),
		}},
	}

	graph, err := EnsureEffectiveGraph(t.Context(), root, mainMod, repo, nil)
	require.NoError(t, err)
	require.Len(t, graph.remoteLock.Modules, 1)
	assert.Equal(t, newer, graph.remoteLock.Modules[0].Commit)
}

type commitTimeClock struct {
	times map[string]time.Time
}

func (clock commitTimeClock) CommitTime(_ context.Context, source, commit string) (time.Time, error) {
	return clock.times[source+"@"+commit], nil
}

type commitAncestryClock struct {
	commitTimeClock
	parents map[string][]string
}

func (clock commitAncestryClock) IsCommitAncestor(_ context.Context, source, ancestor, descendant string) (bool, error) {
	if ancestor == descendant {
		return true, nil
	}
	queue := []string{descendant}
	visited := map[string]bool{descendant: true}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		for _, parent := range clock.parents[source+"@"+current] {
			if parent == ancestor {
				return true, nil
			}
			if !visited[parent] {
				visited[parent] = true
				queue = append(queue, parent)
			}
		}
	}
	return false, nil
}

type clockedPolicyCache struct {
	parentPolicyCache
	clock CommitClock
}

func (c *clockedPolicyCache) CommitTime(ctx context.Context, source, commit string) (time.Time, error) {
	return c.clock.CommitTime(ctx, source, commit)
}

type pseudoUpdateRepo struct {
	cacheDir        string
	commit          string
	versions        []string
	versionsQueried bool
}

func (r *pseudoUpdateRepo) Fetch(_ context.Context, source, version string) (Fetched, error) {
	return Fetched{
		Module:     v1.Module{Name: source, Roots: []string{"."}},
		Lock:       v1.LockedModule{Source: source, Version: r.commit, Commit: r.commit, Hash: versionlessHash},
		CommitTime: time.Unix(1, 0).UTC(),
	}, nil
}

func (r *pseudoUpdateRepo) Install(context.Context, v1.Lock) error { return nil }

func (r *pseudoUpdateRepo) Cached(entry v1.LockedModule) (string, v1.Module, error) {
	return r.cacheDir, v1.Module{Name: entry.Source, Roots: []string{"."}}, nil
}

func (r *pseudoUpdateRepo) Versions(context.Context, string) ([]string, error) {
	r.versionsQueried = true
	return r.versions, nil
}

type clockedOverlayRepo struct {
	*fakeSource
	dirs  map[string]string
	clock CommitClock
}

func (r *clockedOverlayRepo) Install(context.Context, v1.Lock) error { return nil }

func (r *clockedOverlayRepo) Cached(entry v1.LockedModule) (string, v1.Module, error) {
	return r.dirs[entry.Commit], v1.Module{Name: entry.Source, Roots: []string{"."}}, nil
}

func (r *clockedOverlayRepo) CommitTime(ctx context.Context, source, commit string) (time.Time, error) {
	return r.clock.CommitTime(ctx, source, commit)
}
