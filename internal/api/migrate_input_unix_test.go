//go:build unix

package api

import (
	"context"
	"io"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMigrationInputStopsWithoutNewline(t *testing.T) {
	t.Parallel()
	reader, writer, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, reader.Close()) })
	t.Cleanup(func() { require.NoError(t, writer.Close()) })
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	prompt := newMigrationPrompt(migrationInput(ctx, reader), io.Discard)
	done := make(chan error, 1)
	go func() {
		_, err := prompt.confirm(ctx, "Apply?")
		done <- err
	}()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.DeadlineExceeded)
	case <-time.After(3 * time.Second):
		t.Fatal("prompt still blocked after cancellation")
	}
}
