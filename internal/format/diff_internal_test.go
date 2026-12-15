package format

import (
	"context"
	"errors"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An interrupt kills the system diff; Run must report the cancellation, which
// exits 130, not a *Failure, which exits 2.
func TestUnifiedDiffInterruptedIsNoFailure(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("diff"); err != nil {
		t.Skip("no diff program in PATH")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := unifiedDiff(ctx, []byte("a\n"), []byte("b\n"), "a.proto")

	require.ErrorIs(t, err, context.Canceled)
	var failure *Failure
	assert.False(t, errors.As(err, &failure))
}
