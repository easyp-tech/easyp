package main

import (
	"context"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"

	"github.com/easyp-tech/easyp/internal/api"
)

func TestWindowsMigrationInterrupt(t *testing.T) {
	t.Parallel()
	const helper = "EASYP_TEST_MIGRATION_CONSOLE"
	if mode := os.Getenv(helper); mode != "" {
		testMigrationConsole(t, mode)
		return
	}

	// CTRL_C_EVENT targets every process in the console. Give the
	// child its own console so the test cannot interrupt the runner.
	for _, mode := range []string{"ctrl-c", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWindowsMigrationInterrupt$")
			cmd.Dir = t.TempDir()
			cmd.Env = append(os.Environ(), helper+"="+mode)
			cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_CONSOLE, HideWindow: true}
			out, err := cmd.CombinedOutput()
			require.NoError(t, ctx.Err(), "migration did not stop while waiting for input")
			require.NoError(t, err, "%s", out)
		})
	}
}

type migrationConsole struct {
	*os.File
	started chan struct{}
}

func (c migrationConsole) Read(buf []byte) (int, error) {
	close(c.started)
	return c.File.Read(buf)
}

func testMigrationConsole(t *testing.T, mode string) {
	t.Helper()
	in, err := os.OpenFile("CONIN$", os.O_RDWR, 0)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, in.Close()) })
	out, err := os.OpenFile("CONOUT$", os.O_RDWR, 0)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, out.Close()) })

	ctx, stop := signal.NotifyContext(t.Context(), os.Interrupt)
	defer stop()
	app := newApp()
	started := make(chan struct{})
	app.Reader = migrationConsole{File: in, started: started}
	app.Writer = out
	result := make(chan error, 1)
	go func() { result <- app.RunContext(ctx, []string{"easyp", "migrate", "--interactive"}) }()
	select {
	case <-started:
	case err := <-result:
		t.Fatalf("wizard exited before reading: %v", err)
	}
	// Allow the console read to block before interrupting it.
	time.Sleep(100 * time.Millisecond)
	if mode == "ctrl-c" {
		require.NoError(t, windows.GenerateConsoleCtrlEvent(windows.CTRL_C_EVENT, 0))
	} else {
		stop()
	}
	err = <-result
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, api.ExitCodeInterrupted, handleCLIError(ctx, err, io.Discard))
}
