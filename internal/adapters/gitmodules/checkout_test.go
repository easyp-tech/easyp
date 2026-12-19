package gitmodules

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFetchRecordsCommitterDate(t *testing.T) {
	t.Parallel()
	remote := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(remote, "protobuf.mod"), []byte("module "+remote+"\n"), 0o644))
	runTestGit(t, remote, "init", "-q")
	runTestGit(t, remote, "add", ".")
	runTestGit(t, remote, "-c", "user.name=EasyP Test", "-c", "user.email=test@example.com", "commit", "-qm", "initial")
	commit := strings.TrimSpace(runTestGit(t, remote, "rev-parse", "HEAD"))
	stamp := strings.TrimSpace(runTestGit(t, remote, "log", "-1", "--format=%ct", commit))

	fetched, err := (&Cache{root: t.TempDir()}).Fetch(t.Context(), remote, commit)

	require.NoError(t, err)
	seconds, err := strconv.ParseInt(stamp, 10, 64)
	require.NoError(t, err)
	assert.Equal(t, commit, fetched.Lock.Commit)
	assert.True(t, time.Unix(seconds, 0).UTC().Equal(fetched.CommitTime))
}

func TestFetchUnprefixedNumericTag(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		same    bool
		wantErr string
	}{
		{name: "numeric_tag_only"},
		{name: "same_commit", same: true},
		{name: "different_commits", wantErr: "resolve to different commits"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			remote := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(remote, "protobuf.mod"), []byte("module "+remote+"\n"), 0o644))
			runTestGit(t, remote, "init", "-q")
			runTestGit(t, remote, "add", ".")
			runTestGit(t, remote, "-c", "user.name=EasyP Test", "-c", "user.email=test@example.com", "commit", "-qm", "initial")
			runTestGit(t, remote, "tag", "0.0.326")
			first := strings.TrimSpace(runTestGit(t, remote, "rev-parse", "HEAD"))
			if tt.same {
				runTestGit(t, remote, "tag", "v0.0.326")
			}
			if tt.wantErr != "" {
				require.NoError(t, os.WriteFile(filepath.Join(remote, "extra.txt"), []byte("next"), 0o644))
				runTestGit(t, remote, "add", ".")
				runTestGit(t, remote, "-c", "user.name=EasyP Test", "-c", "user.email=test@example.com", "commit", "-qm", "second")
				runTestGit(t, remote, "tag", "v0.0.326")
			}

			fetched, err := (&Cache{root: t.TempDir()}).Fetch(t.Context(), remote, "v0.0.326")

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "v0.0.326", fetched.Lock.Version)
			assert.Equal(t, first, fetched.Lock.Commit)
			versions, err := (&Cache{root: t.TempDir()}).Versions(t.Context(), remote)
			require.NoError(t, err)
			assert.Equal(t, []string{"v0.0.326"}, versions)
		})
	}
}

func TestFetchShortSemverAndNumericTags(t *testing.T) {
	t.Parallel()
	remote := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(remote, "protobuf.mod"), []byte("module "+remote+"\n"), 0o644))
	runTestGit(t, remote, "init", "-q")
	runTestGit(t, remote, "add", ".")
	runTestGit(t, remote, "-c", "user.name=EasyP Test", "-c", "user.email=test@example.com", "commit", "-qm", "initial")
	commit := strings.TrimSpace(runTestGit(t, remote, "rev-parse", "HEAD"))
	for _, tag := range []string{"v1", "v1.2", "0.0.326", "v0.0.326"} {
		runTestGit(t, remote, "tag", tag)
	}

	versions, err := (&Cache{root: t.TempDir()}).Versions(t.Context(), remote)
	require.NoError(t, err)
	assert.Equal(t, []string{"v0.0.326", "v1", "v1.2"}, versions)

	for _, tt := range []struct {
		name      string
		requested string
		wantVer   string
	}{
		{name: "short_major", requested: "v1", wantVer: "v1"},
		{name: "short_minor", requested: "v1.2", wantVer: "v1.2"},
		{name: "canonical_numeric", requested: "v0.0.326", wantVer: "v0.0.326"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fetched, err := (&Cache{root: t.TempDir()}).Fetch(t.Context(), remote, tt.requested)
			require.NoError(t, err)
			assert.Equal(t, tt.wantVer, fetched.Lock.Version)
			assert.Equal(t, commit, fetched.Lock.Commit)
		})
	}

	// selectModuleTag matches exact valid semver tags and canonicalizes 0.0.326 -> v0.0.326.
	tags := []moduleTag{
		{name: "v1", commit: commit},
		{name: "v1.2", commit: commit},
		{name: "0.0.326", commit: commit},
	}
	for _, tc := range []struct {
		requested string
		wantTag   string
		wantOK    bool
	}{
		{requested: "v1", wantTag: "v1", wantOK: true},
		{requested: "v1.2", wantTag: "v1.2", wantOK: true},
		{requested: "0.0.326", wantTag: "0.0.326", wantOK: true},
		{requested: "v0.0.326", wantTag: "0.0.326", wantOK: true},
		{requested: "1.2", wantOK: false},
	} {
		got, ok, err := selectModuleTag(tags, tc.requested)
		require.NoError(t, err)
		assert.Equal(t, tc.wantOK, ok, "requested=%s", tc.requested)
		assert.Equal(t, tc.wantTag, got, "requested=%s", tc.requested)
	}
}

func TestFetchV1ModuleRemovesTemporaryCheckouts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		version    string
		useCommit  bool
		invalidMod bool
		wantErr    string
	}{
		{name: "head"},
		{name: "commit", useCommit: true},
		{name: "tag", version: "v1.0.0"},
		{name: "missing tag", version: "v1.1.0", wantErr: "was not found"},
		{name: "invalid module at head", invalidMod: true, wantErr: "declares module"},
		{name: "invalid module at commit", invalidMod: true, useCommit: true, wantErr: "declares module"},
		{name: "invalid module at tag", invalidMod: true, version: "v1.0.0", wantErr: "declares module"},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			remote := t.TempDir()
			moduleName := remote
			if tt.invalidMod {
				moduleName = "example.com/other"
			}
			require.NoError(t, os.WriteFile(filepath.Join(remote, "protobuf.mod"), []byte("module "+moduleName+"\n"), 0o644))
			runTestGit(t, remote, "init", "-q")
			runTestGit(t, remote, "add", ".")
			runTestGit(t, remote, "-c", "user.name=EasyP Test", "-c", "user.email=test@example.com", "commit", "-qm", "initial")
			runTestGit(t, remote, "tag", "v1.0.0")
			commit := strings.TrimSpace(runTestGit(t, remote, "rev-parse", "HEAD"))
			version := tt.version
			if tt.useCommit {
				version = commit
			}
			cache := t.TempDir()

			module, err := (&Cache{root: cache}).Fetch(t.Context(), remote, version)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
				assert.Equal(t, commit, module.Lock.Commit)
				assert.Equal(t, remote, module.Module.Name)
				assert.Equal(t, remote, module.Lock.Source)
			}
			entries, err := os.ReadDir(cache)
			require.NoError(t, err)
			for _, entry := range entries {
				assert.Contains(t, []string{"objects", "modules", "sources"}, entry.Name(), "temporary checkout was not removed")
			}
		})
	}
}
