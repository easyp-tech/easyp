package gitcommand

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultGitTimeoutIsFiveMinutes(t *testing.T) {
	t.Setenv("EASYP_GIT_TIMEOUT", "")
	timeout, err := Timeout()
	require.NoError(t, err)
	assert.Equal(t, 5*time.Minute, timeout)
}

func TestEarlierCallerDeadlineWins(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	_, err := Run(ctx, "", nil, "-c", "alias.easyp-wait=!exec sleep 1", "easyp-wait")
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.ErrorIs(t, ctx.Err(), context.DeadlineExceeded)
}

func TestCancelledCallerDoesNotRunGit(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := Run(ctx, "", nil, "--version")
	require.ErrorIs(t, err, context.Canceled)
}

func TestGitStdoutDoesNotContainStderr(t *testing.T) {
	t.Parallel()
	data, err := Run(t.Context(), "", nil, "-c", "alias.easyp-output=!printf committed; printf diagnostic >&2", "easyp-output")
	require.NoError(t, err)
	assert.Equal(t, "committed", string(data))
}

func TestGitCommandEnvSetsNonInteractiveDefaults(t *testing.T) {
	t.Parallel()

	env := gitCommandEnv([]string{"PATH=/usr/bin"})
	assert.Contains(t, env, "GIT_TERMINAL_PROMPT=0")
	assert.Contains(t, env, "GIT_SSH_COMMAND="+defaultGitSSHCommand)

	withCustomSSH := gitCommandEnv([]string{"GIT_SSH_COMMAND=ssh -i /tmp/key"})
	assert.Contains(t, withCustomSSH, "GIT_TERMINAL_PROMPT=0")
	assert.Contains(t, withCustomSSH, "GIT_SSH_COMMAND=ssh -i /tmp/key")
	assert.NotContains(t, withCustomSSH, "GIT_SSH_COMMAND="+defaultGitSSHCommand)

	withLegacySSH := gitCommandEnv([]string{"GIT_SSH=/usr/local/bin/custom-ssh"})
	assert.Contains(t, withLegacySSH, "GIT_TERMINAL_PROMPT=0")
	assert.NotContains(t, withLegacySSH, "GIT_SSH_COMMAND="+defaultGitSSHCommand)

	withEmptySSH := gitCommandEnv([]string{"GIT_SSH_COMMAND="})
	assert.Contains(t, withEmptySSH, "GIT_SSH_COMMAND="+defaultGitSSHCommand)
}
