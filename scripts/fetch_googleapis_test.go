package scripts

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// runFetchGoogleapis runs fetch-googleapis.sh against a local repository
// instead of GitHub.
func runFetchGoogleapis(t *testing.T, repo, commit, dir string) (string, error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "sh", "fetch-googleapis.sh", commit, dir)
	cmd.Env = append(os.Environ(), "GOOGLEAPIS_REPO="+repo)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stderr.String(), err
}

// localRepo creates a repository with one commit and returns its path and
// commit hash.
func localRepo(t *testing.T) (string, string) {
	t.Helper()
	repo := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a.proto"), []byte("syntax = \"proto3\";\n"), 0o644))
	for _, args := range [][]string{
		{"init", "-q"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "add", "a.proto"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "init"},
		// Allow fetching a commit by hash, as GitHub does.
		{"config", "uploadpack.allowAnySHA1InWant", "true"},
	} {
		out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", repo}, args...)...).CombinedOutput()
		require.NoError(t, err, string(out))
	}
	out, err := exec.CommandContext(t.Context(), "git", "-C", repo, "rev-parse", "HEAD").Output()
	require.NoError(t, err)
	return repo, strings.TrimSpace(string(out))
}

func TestFetchGoogleapis(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the script needs a POSIX shell")
	}
	t.Parallel()
	repo, commit := localRepo(t)

	t.Run("checks out into a new directory", func(t *testing.T) {
		t.Parallel()
		dir := filepath.Join(t.TempDir(), "cache", "googleapis")

		stderr, err := runFetchGoogleapis(t, repo, commit, dir)

		require.NoError(t, err, stderr)
		require.FileExists(t, filepath.Join(dir, "a.proto"))
	})

	t.Run("reuses a checkout of the commit", func(t *testing.T) {
		t.Parallel()
		dir := filepath.Join(t.TempDir(), "googleapis")
		stderr, err := runFetchGoogleapis(t, repo, commit, dir)
		require.NoError(t, err, stderr)
		marker := filepath.Join(dir, "local.txt")
		require.NoError(t, os.WriteFile(marker, nil, 0o644))

		stderr, err = runFetchGoogleapis(t, repo, commit, dir)

		require.NoError(t, err, stderr)
		require.FileExists(t, marker)
	})

	t.Run("fills an empty directory", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()

		stderr, err := runFetchGoogleapis(t, repo, commit, dir)

		require.NoError(t, err, stderr)
		require.FileExists(t, filepath.Join(dir, "a.proto"))
	})

	t.Run("fills an empty directory inside another checkout of the commit", func(t *testing.T) {
		t.Parallel()
		outer := filepath.Join(t.TempDir(), "outer")
		out, err := exec.CommandContext(t.Context(), "git", "clone", "-q", repo, outer).CombinedOutput()
		require.NoError(t, err, string(out))
		dir := filepath.Join(outer, "cache", "googleapis")
		require.NoError(t, os.MkdirAll(dir, 0o755))

		stderr, err := runFetchGoogleapis(t, repo, commit, dir)

		require.NoError(t, err, stderr)
		require.FileExists(t, filepath.Join(dir, "a.proto"))
	})

	t.Run("refuses a directory with other content", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		precious := filepath.Join(dir, "precious.txt")
		require.NoError(t, os.WriteFile(precious, []byte("keep"), 0o644))

		stderr, err := runFetchGoogleapis(t, repo, commit, dir)

		require.Error(t, err)
		require.Contains(t, stderr, dir)
		require.FileExists(t, precious)
	})

	t.Run("refuses a checkout of another revision", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		stderr, err := runFetchGoogleapis(t, repo, commit, dir)
		require.NoError(t, err, stderr)

		stderr, err = runFetchGoogleapis(t, repo, strings.Repeat("0", 40), dir)

		require.Error(t, err)
		require.Contains(t, stderr, dir)
		require.FileExists(t, filepath.Join(dir, "a.proto"))
	})

	t.Run("leaves nothing behind when the fetch fails", func(t *testing.T) {
		t.Parallel()
		parent := t.TempDir()
		dir := filepath.Join(parent, "googleapis")

		_, err := runFetchGoogleapis(t, repo, strings.Repeat("0", 40), dir)

		require.Error(t, err)
		entries, readErr := os.ReadDir(parent)
		require.NoError(t, readErr)
		require.Empty(t, entries)
	})
}
