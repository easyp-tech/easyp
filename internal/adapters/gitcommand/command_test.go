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
	assert.NotContains(t, err.Error(), "EASYP_GIT_TIMEOUT")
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

func TestGitCommandEnvPreservesSSHConfig(t *testing.T) {
	t.Parallel()

	env := gitCommandEnv([]string{"PATH=/usr/bin"})
	assert.Contains(t, env, "GIT_TERMINAL_PROMPT=0")
	for _, entry := range env {
		assert.NotContains(t, entry, "GIT_SSH_COMMAND=", "must not inject GIT_SSH_COMMAND that would override core.sshCommand")
	}

	withCustomSSH := gitCommandEnv([]string{"GIT_SSH_COMMAND=ssh -i /tmp/key"})
	assert.Contains(t, withCustomSSH, "GIT_TERMINAL_PROMPT=0")
	assert.Contains(t, withCustomSSH, "GIT_SSH_COMMAND=ssh -i /tmp/key")
}

func TestGitCommandHonorsCoreSSHCommand(t *testing.T) {
	t.Setenv("GIT_SSH_COMMAND", "")
	t.Setenv("GIT_SSH", "")
	out, err := Run(t.Context(), "", nil, "-c", "core.sshCommand=ssh -i /tmp/custom", "config", "--get", "core.sshCommand")
	require.NoError(t, err)
	assert.Equal(t, "ssh -i /tmp/custom\n", string(out))
}
