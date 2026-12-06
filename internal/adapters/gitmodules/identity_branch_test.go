package gitmodules

import (
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func runGitBranchFixture(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %v: %s", args, string(out))
}

func TestWorkspaceDefaultBranch(t *testing.T) {
	t.Parallel()

	t.Run("non-git directory falls back to main", func(t *testing.T) {
		t.Parallel()
		assert.Equal(t, "main", WorkspaceDefaultBranch(t.Context(), t.TempDir()))
	})

	t.Run("unborn master branch", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		runGitBranchFixture(t, dir, "init", "-b", "master", "-q")
		assert.Equal(t, "master", WorkspaceDefaultBranch(t.Context(), dir))
	})

	t.Run("feature branch still detects master default", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		runGitBranchFixture(t, dir, "init", "-b", "master", "-q")
		runGitBranchFixture(t, dir, "config", "user.email", "test@example.com")
		runGitBranchFixture(t, dir, "config", "user.name", "Test")
		runGitBranchFixture(t, dir, "commit", "--allow-empty", "-m", "init", "-q")
		runGitBranchFixture(t, dir, "checkout", "-b", "feat/work", "-q")
		assert.Equal(t, "master", WorkspaceDefaultBranch(t.Context(), dir))
	})

	t.Run("origin HEAD wins over local main", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		runGitBranchFixture(t, dir, "init", "-b", "main", "-q")
		runGitBranchFixture(t, dir, "config", "user.email", "test@example.com")
		runGitBranchFixture(t, dir, "config", "user.name", "Test")
		runGitBranchFixture(t, dir, "commit", "--allow-empty", "-m", "init", "-q")
		runGitBranchFixture(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
		assert.Equal(t, "trunk", WorkspaceDefaultBranch(t.Context(), dir))
	})
}
