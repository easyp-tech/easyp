package gitcommand

import (
	"bytes"
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/easyp-tech/easyp/internal/logger"
)

func TestProgressIdentifiesPhaseAndStopsAfterCompletion(t *testing.T) {
	t.Parallel()
	var output synchronizedBuffer
	log := logger.New(slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug})))
	finish := startProgress(t.Context(), log.With(slog.String("source", "example.test/contracts")), "legacy archive proof", 5*time.Millisecond)
	require.Eventually(t, func() bool { return bytes.Contains(output.bytes(), []byte("still running")) }, time.Second, time.Millisecond)
	finish(context.DeadlineExceeded)
	data := output.bytes()
	assert.Contains(t, string(data), `"source":"example.test/contracts"`)
	assert.Contains(t, string(data), `"phase":"legacy archive proof"`)
	assert.Contains(t, string(data), `"elapsed":`)
	assert.Contains(t, string(data), `"status":"timeout"`)
	time.Sleep(20 * time.Millisecond)
	assert.Equal(t, data, output.bytes(), "progress must stop when the operation returns")
}

func TestGitCommandDiagnosticsPreserveStdout(t *testing.T) {
	t.Parallel()
	var output synchronizedBuffer
	log := logger.New(slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug})))
	ctx := WithLogger(t.Context(), log)
	data, err := Run(ctx, "", nil, "--version")
	require.NoError(t, err)
	assert.Contains(t, string(data), "git version")
	assert.Contains(t, string(output.bytes()), `"phase":"git"`)
	assert.Contains(t, string(output.bytes()), `"status":"complete"`)
	assert.Contains(t, string(output.bytes()), `"timeout":`)
}

func TestNestedProgressSuppressesParentHeartbeatUntilChildFinishes(t *testing.T) {
	t.Parallel()

	var output synchronizedBuffer
	log := logger.New(slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelInfo})))
	parentCtx := WithLogger(t.Context(), log.With(slog.String("source", "github.com/googleapis/googleapis")))
	childCtx := WithAttributes(parentCtx, slog.String("command", "clone"))

	parentState := parentCtx.Value(loggerKey{}).(progressContext)
	childState := childCtx.Value(loggerKey{}).(progressContext)

	finishParent := startProgressWithTracker(parentCtx, parentState.log, parentState.tracker, "resolve module", 5*time.Millisecond)
	finishChild := startProgressWithTracker(childCtx, childState.log, childState.tracker, "git", 5*time.Millisecond)

	require.Eventually(t, func() bool {
		return bytes.Count(output.bytes(), []byte(`"msg":"Dependency operation still running"`)) >= 2
	}, time.Second, time.Millisecond)

	finishChild(nil)
	duringChild := string(output.bytes())
	assert.Contains(t, duringChild, `"phase":"git"`)
	assert.Contains(t, duringChild, `"command":"clone"`)
	assert.NotContains(t, duringChild, `"phase":"resolve module"`, "outer phase must not emit duplicate heartbeats while child phase is active")

	beforeParentResume := len(duringChild)
	require.Eventually(t, func() bool {
		latest := string(output.bytes())
		return len(latest) > beforeParentResume && bytes.Contains([]byte(latest[beforeParentResume:]), []byte(`"phase":"resolve module"`))
	}, time.Second, time.Millisecond)

	finishParent(nil)
}

func TestIndependentLoggerScopesEmitConcurrentHeartbeats(t *testing.T) {
	t.Parallel()

	var output synchronizedBuffer
	baseLog := logger.New(slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelInfo})))
	ctxA := WithLogger(t.Context(), baseLog.With(slog.String("source", "example.com/a")))
	ctxB := WithLogger(t.Context(), baseLog.With(slog.String("source", "example.com/b")))

	stateA := ctxA.Value(loggerKey{}).(progressContext)
	stateB := ctxB.Value(loggerKey{}).(progressContext)

	finishA := startProgressWithTracker(ctxA, stateA.log, stateA.tracker, "resolve module", 5*time.Millisecond)
	finishB := startProgressWithTracker(ctxB, stateB.log, stateB.tracker, "resolve module", 5*time.Millisecond)

	require.Eventually(t, func() bool {
		raw := output.bytes()
		return bytes.Contains(raw, []byte(`"source":"example.com/a"`)) && bytes.Contains(raw, []byte(`"source":"example.com/b"`))
	}, time.Second, time.Millisecond)

	finishB(nil)
	finishA(nil)
}

type synchronizedBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *synchronizedBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(data)
}

func (b *synchronizedBuffer) bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return bytes.Clone(b.buffer.Bytes())
}
