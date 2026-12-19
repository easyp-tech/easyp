package gitmodules

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	v1 "github.com/easyp-tech/easyp/internal/config/v1"
	"github.com/easyp-tech/easyp/internal/modules"
)

func runTestGitEnv(t *testing.T, dir string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

func commitWithTime(t *testing.T, dir string, unixSeconds int64, msg string) string {
	t.Helper()
	stamp := fmt.Sprintf("%d +0000", unixSeconds)
	runTestGitEnv(t, dir, []string{
		"GIT_AUTHOR_DATE=" + stamp,
		"GIT_COMMITTER_DATE=" + stamp,
	}, "-c", "user.name=EasyP Test", "-c", "user.email=test@example.com", "commit", "-qm", msg)
	return strings.TrimSpace(runTestGit(t, dir, "rev-parse", "HEAD"))
}

type failingBSRResolver struct {
	called bool
}

func (r *failingBSRResolver) Resolve(_ context.Context, _ v1.BSRDependency) (v1.BSRResolution, error) {
	r.called = true
	return v1.BSRResolution{}, fmt.Errorf("BSR resolver must not be called")
}

func TestCachedCommitTimeIsStrictlyReadOnly(t *testing.T) {
	t.Parallel()
	remote := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(remote, "protobuf.mod"), []byte("module "+remote+"\n"), 0o644))
	runTestGit(t, remote, "init", "-q")
	runTestGit(t, remote, "add", ".")
	commit := commitWithTime(t, remote, 1700000100, "initial")

	cacheDir := filepath.Join(t.TempDir(), "cache")
	cache := New(cacheDir)

	_, err := cache.CachedCommitTime(t.Context(), remote, commit)
	require.ErrorContains(t, err, "not in local object cache")
	_, statErr := os.Stat(cacheDir)
	assert.ErrorIs(t, statErr, os.ErrNotExist, "CachedCommitTime must not create cache directories on a miss")

	// Populate via Fetch, then take the remote offline.
	_, err = cache.Fetch(t.Context(), remote, commit)
	require.NoError(t, err)
	require.NoError(t, os.Rename(remote, remote+"-offline"))

	stamp, err := cache.CachedCommitTime(t.Context(), remote, commit)
	require.NoError(t, err)
	assert.True(t, time.Unix(1700000100, 0).UTC().Equal(stamp))
}

func TestCommitTimeDoesNotWriteUnpinnedSnapshotsOrResolveBSR(t *testing.T) {
	t.Parallel()
	depB := filepath.Join(t.TempDir(), "dep-b")
	require.NoError(t, os.MkdirAll(depB, 0o755))
	// Older commit carries a Buf BSR declaration that would trigger BSR resolution if Fetch ran.
	require.NoError(t, os.WriteFile(filepath.Join(depB, "buf.yaml"), []byte("version: v1\ndeps:\n  - buf.build/googleapis/googleapis\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(depB, "b.proto"), []byte("syntax = \"proto3\";\npackage b;\nmessage B {}\n"), 0o644))
	runTestGit(t, depB, "init", "-q")
	runTestGit(t, depB, "add", ".")
	olderB := commitWithTime(t, depB, 1700000100, "older-b")

	// Newer commit is a native module with no BSR dependencies.
	require.NoError(t, os.Remove(filepath.Join(depB, "buf.yaml")))
	require.NoError(t, os.WriteFile(filepath.Join(depB, "protobuf.mod"), []byte("module "+depB+"\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(depB, "b.proto"), []byte("syntax = \"proto3\";\npackage b;\nmessage B { string v = 1; }\n"), 0o644))
	runTestGit(t, depB, "add", "-A")
	newerB := commitWithTime(t, depB, 1700000200, "newer-b")

	depA := filepath.Join(t.TempDir(), "dep-a")
	require.NoError(t, os.MkdirAll(depA, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(depA, "protobuf.mod"), []byte("module "+depA+"\nrequire "+depB+" "+olderB+"\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(depA, "a.proto"), []byte("syntax = \"proto3\";\npackage a;\nimport \"b.proto\";\nmessage A { b.B b = 1; }\n"), 0o644))
	runTestGit(t, depA, "init", "-q")
	runTestGit(t, depA, "add", ".")
	commitA := commitWithTime(t, depA, 1700000150, "commit-a")

	// Compute real lock entries using a throwaway cache.
	prepCache := New(t.TempDir())
	fetchedA, err := prepCache.Fetch(t.Context(), depA, commitA)
	require.NoError(t, err)
	fetchedBNew, err := prepCache.Fetch(t.Context(), depB, newerB)
	require.NoError(t, err)

	// Direct CommitTime call on a cold cache must not invoke BSR or write modules/ or sources/.
	bsr := &failingBSRResolver{}
	directCache := NewWithBSRResolver(t.TempDir(), bsr)
	stamp, err := directCache.CommitTime(t.Context(), depB, olderB)
	require.NoError(t, err)
	assert.True(t, time.Unix(1700000100, 0).UTC().Equal(stamp))
	assert.False(t, bsr.called)
	_, modulesErr := os.Stat(filepath.Join(directCache.root, "modules"))
	assert.ErrorIs(t, modulesErr, os.ErrNotExist)
	_, sourcesErr := os.Stat(filepath.Join(directCache.root, "sources"))
	assert.ErrorIs(t, sourcesErr, os.ErrNotExist)

	// EnsureFrozenSources on a cold cache with a failing BSR resolver must install
	// ONLY locked snapshots (depA@commitA and depB@newerB), never depB@olderB.
	project := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(project, v1.ModuleFile), []byte("module example.com/app\nrequire (\n\t"+depA+" "+commitA+"\n\t"+depB+" "+newerB+"\n)\n"), 0o644))
	rawLock, err := yaml.Marshal(v1.Lock{Version: "v1", Modules: []v1.LockedModule{fetchedA.Lock, fetchedBNew.Lock}})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(project, v1.LockFile), rawLock, 0o644))

	frozenBSR := &failingBSRResolver{}
	frozenCache := NewWithBSRResolver(t.TempDir(), frozenBSR)
	roots, err := modules.EnsureFrozenSources(t.Context(), project, frozenCache)
	require.NoError(t, err)
	assert.NotEmpty(t, roots)
	assert.False(t, frozenBSR.called)

	// Verify modules/ for depB has ONLY newerB (1 snapshot), never olderB.
	depBModuleDir := filepath.Join(frozenCache.root, "modules", v1CacheSourceKey(depB))
	entries, err := os.ReadDir(depBModuleDir)
	require.NoError(t, err)
	var snapshotDirs []string
	for _, entry := range entries {
		if entry.IsDir() {
			snapshotDirs = append(snapshotDirs, entry.Name())
		}
	}
	assert.Equal(t, []string{filepath.Base(v1ModuleCachePath(frozenCache.root, fetchedBNew.Lock))}, snapshotDirs)

	// Verify sources/ for depB has ONLY newerB.json, never olderB.json.
	_, olderBindingErr := os.Stat(sourceBindingPath(frozenCache.root, v1.LockedModule{Source: depB, Commit: olderB}))
	assert.ErrorIs(t, olderBindingErr, os.ErrNotExist)
	_, newerBindingErr := os.Stat(sourceBindingPath(frozenCache.root, fetchedBNew.Lock))
	assert.NoError(t, newerBindingErr)

	// Take both remotes offline: frozen validation on warm cache must still succeed with zero network.
	require.NoError(t, os.Rename(depA, depA+"-offline"))
	require.NoError(t, os.Rename(depB, depB+"-offline"))
	roots, err = modules.EnsureFrozenSources(t.Context(), project, frozenCache)
	require.NoError(t, err)
	assert.NotEmpty(t, roots)
}

func TestIsCommitAncestorUnderDepthOne(t *testing.T) {
	t.Parallel()
	const sameSecond = 1700000500

	remote := filepath.Join(t.TempDir(), "repo")
	require.NoError(t, os.MkdirAll(remote, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(remote, "protobuf.mod"), []byte("module "+remote+"\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(remote, "a.proto"), []byte("syntax = \"proto3\";\n"), 0o644))
	runTestGit(t, remote, "init", "-q")
	runTestGit(t, remote, "add", ".")
	c1 := commitWithTime(t, remote, sameSecond, "c1")

	require.NoError(t, os.WriteFile(filepath.Join(remote, "b.proto"), []byte("syntax = \"proto3\";\n"), 0o644))
	runTestGit(t, remote, "add", ".")
	c2 := commitWithTime(t, remote, sameSecond, "c2")

	require.NoError(t, os.WriteFile(filepath.Join(remote, "c.proto"), []byte("syntax = \"proto3\";\n"), 0o644))
	runTestGit(t, remote, "add", ".")
	c3 := commitWithTime(t, remote, sameSecond, "c3")

	// Create a sibling branch from c1 in the same Unix second, then merge c2 + c4.
	runTestGit(t, remote, "checkout", "-q", "-b", "sibling", c1)
	require.NoError(t, os.WriteFile(filepath.Join(remote, "d.proto"), []byte("syntax = \"proto3\";\n"), 0o644))
	runTestGit(t, remote, "add", ".")
	c4 := commitWithTime(t, remote, sameSecond, "c4")

	stamp := fmt.Sprintf("%d +0000", sameSecond)
	runTestGitEnv(t, remote, []string{
		"GIT_AUTHOR_DATE=" + stamp,
		"GIT_COMMITTER_DATE=" + stamp,
	}, "-c", "user.name=EasyP Test", "-c", "user.email=test@example.com", "merge", "-q", "--no-ff", "-m", "merge", c2)
	mergeCommit := strings.TrimSpace(runTestGit(t, remote, "rev-parse", "HEAD"))

	cache := New(t.TempDir())
	// Fetch each commit individually (each uses --depth=1 into objects/<key>).
	var fetchedC1, fetchedC2, fetchedC3, fetchedC4, fetchedMerge modules.Fetched
	var err error
	fetchedC1, err = cache.Fetch(t.Context(), remote, c1)
	require.NoError(t, err)
	fetchedC2, err = cache.Fetch(t.Context(), remote, c2)
	require.NoError(t, err)
	fetchedC3, err = cache.Fetch(t.Context(), remote, c3)
	require.NoError(t, err)
	fetchedC4, err = cache.Fetch(t.Context(), remote, c4)
	require.NoError(t, err)
	fetchedMerge, err = cache.Fetch(t.Context(), remote, mergeCommit)
	require.NoError(t, err)

	// Remove remote completely to prove IsCommitAncestor is 100% zero-network.
	require.NoError(t, os.Rename(remote, remote+"-offline"))

	ok, err := cache.IsCommitAncestor(t.Context(), remote, c1, c2)
	require.NoError(t, err)
	assert.True(t, ok, "direct parent under --depth=1 must be detected via cat-file commit")

	ok, err = cache.IsCommitAncestor(t.Context(), remote, c2, c1)
	require.NoError(t, err)
	assert.False(t, ok)

	ok, err = cache.IsCommitAncestor(t.Context(), remote, c1, c3)
	require.NoError(t, err)
	assert.True(t, ok, "multi-hop cached parent chain must be detected")

	ok, err = cache.IsCommitAncestor(t.Context(), remote, c2, c4)
	require.NoError(t, err)
	assert.False(t, ok, "unrelated same-second siblings must not report ancestry")

	ok, err = cache.IsCommitAncestor(t.Context(), remote, c4, c2)
	require.NoError(t, err)
	assert.False(t, ok)

	for _, ancestor := range []string{c1, c2, c4} {
		ok, err = cache.IsCommitAncestor(t.Context(), remote, ancestor, mergeCommit)
		require.NoError(t, err)
		assert.True(t, ok, "merge commit must reach %s", ancestor)
	}

	// Verify runtime ValidateRequirementsWithClock agrees with the tie-breaker.
	require.NoError(t, modules.ValidateRequirementsWithClock(t.Context(), []v1.Requirement{{Module: remote, Version: c1}}, v1.Lock{Version: "v1", Modules: []v1.LockedModule{fetchedC3.Lock}}, cache))
	require.NoError(t, modules.ValidateRequirementsWithClock(t.Context(), []v1.Requirement{{Module: remote, Version: c2}}, v1.Lock{Version: "v1", Modules: []v1.LockedModule{fetchedMerge.Lock}}, cache))
	require.ErrorContains(t, modules.ValidateRequirementsWithClock(t.Context(), []v1.Requirement{{Module: remote, Version: c3}}, v1.Lock{Version: "v1", Modules: []v1.LockedModule{fetchedC1.Lock}}, cache), "does not satisfy")
	require.ErrorContains(t, modules.ValidateRequirementsWithClock(t.Context(), []v1.Requirement{{Module: remote, Version: c2}}, v1.Lock{Version: "v1", Modules: []v1.LockedModule{fetchedC4.Lock}}, cache), "does not satisfy")
	_ = fetchedC2
}

func TestCommitTimeConcurrentAccess(t *testing.T) {
	t.Parallel()
	remote := filepath.Join(t.TempDir(), "repo")
	require.NoError(t, os.MkdirAll(remote, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(remote, "protobuf.mod"), []byte("module "+remote+"\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(remote, "a.proto"), []byte("syntax = \"proto3\";\n"), 0o644))
	runTestGit(t, remote, "init", "-q")
	runTestGit(t, remote, "add", ".")
	c1 := commitWithTime(t, remote, 1700000100, "c1")

	require.NoError(t, os.WriteFile(filepath.Join(remote, "b.proto"), []byte("syntax = \"proto3\";\n"), 0o644))
	runTestGit(t, remote, "add", ".")
	c2 := commitWithTime(t, remote, 1700000100, "c2")

	cache := New(t.TempDir())
	fetched2, err := cache.Fetch(t.Context(), remote, c2)
	require.NoError(t, err)

	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for range 4 {
		wg.Add(3)
		go func() {
			defer wg.Done()
			stamp, callErr := cache.CommitTime(t.Context(), remote, c1)
			if callErr == nil && !time.Unix(1700000100, 0).UTC().Equal(stamp) {
				callErr = fmt.Errorf("unexpected c1 timestamp %v", stamp)
			}
			errs <- callErr
		}()
		go func() {
			defer wg.Done()
			_, callErr := cache.IsCommitAncestor(t.Context(), remote, c1, c2)
			errs <- callErr
		}()
		go func() {
			defer wg.Done()
			errs <- cache.Install(t.Context(), v1.Lock{Version: "v1", Modules: []v1.LockedModule{fetched2.Lock}})
		}()
	}
	wg.Wait()
	close(errs)
	for callErr := range errs {
		require.NoError(t, callErr)
	}
}
