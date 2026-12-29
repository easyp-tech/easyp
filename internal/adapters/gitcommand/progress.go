package gitcommand

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/easyp-tech/easyp/internal/logger"
)

type loggerKey struct{}

type progressContext struct {
	log     logger.Logger
	tracker *phaseTracker
}

// phaseTracker records nested active phases within one module operation so only
// the innermost phase emits periodic "still running" heartbeats.
type phaseTracker struct {
	mu     sync.Mutex
	nextID uint64
	active []uint64
}

func (t *phaseTracker) enter() uint64 {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.nextID++
	id := t.nextID
	t.active = append(t.active, id)
	return id
}

func (t *phaseTracker) leave(id uint64) {
	if t == nil || id == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := len(t.active) - 1; i >= 0; i-- {
		if t.active[i] == id {
			t.active = append(t.active[:i], t.active[i+1:]...)
			return
		}
	}
}

func (t *phaseTracker) isCurrent(id uint64) bool {
	if t == nil || id == 0 {
		return true
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.active) == 0 || t.active[len(t.active)-1] == id
}

// Debug adds phase details to the current dependency's diagnostics.
func Debug(ctx context.Context, message string, attrs ...slog.Attr) {
	if state, ok := ctx.Value(loggerKey{}).(progressContext); ok {
		state.log.Debug(ctx, message, attrs...)
	}
}

// WithLogger scopes dependency diagnostics without changing resolution inputs.
// Nested Git and snapshot operations inherit the module and revision attributes
// and share a nested phase tracker so outer phases pause duplicate heartbeats
// while an inner child phase is running.
func WithLogger(ctx context.Context, log logger.Logger) context.Context {
	return context.WithValue(ctx, loggerKey{}, progressContext{
		log:     log,
		tracker: &phaseTracker{},
	})
}

// WithAttributes adds diagnostic scope to an existing dependency logger.
func WithAttributes(ctx context.Context, attrs ...slog.Attr) context.Context {
	if state, ok := ctx.Value(loggerKey{}).(progressContext); ok {
		return context.WithValue(ctx, loggerKey{}, progressContext{
			log:     state.log.With(attrs...),
			tracker: state.tracker,
		})
	}
	return ctx
}

// Start reports a phase's start, periodic progress and final elapsed time.
// Call the returned function exactly once with the operation's result.
func Start(ctx context.Context, phase string, attrs ...slog.Attr) func(error) {
	state, ok := ctx.Value(loggerKey{}).(progressContext)
	if !ok {
		return func(error) {}
	}
	return startProgressWithTracker(ctx, state.log.With(attrs...), state.tracker, phase, 15*time.Second)
}

func startProgress(ctx context.Context, log logger.Logger, phase string, interval time.Duration) func(error) {
	return startProgressWithTracker(ctx, log, nil, phase, interval)
}

func startProgressWithTracker(ctx context.Context, log logger.Logger, tracker *phaseTracker, phase string, interval time.Duration) func(error) {
	started := time.Now()
	phaseID := tracker.enter()
	log = log.With(slog.String("phase", phase))
	log.Debug(ctx, "Dependency operation started")
	stop := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				if tracker.isCurrent(phaseID) {
					log.Info(ctx, "Dependency operation still running", slog.Duration("elapsed", time.Since(started)))
				}
			case <-ctx.Done():
				return
			case <-stop:
				return
			}
		}
	}()
	return func(err error) {
		close(stop)
		<-stopped
		tracker.leave(phaseID)
		status := "complete"
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			status = "timeout"
		case errors.Is(err, context.Canceled):
			status = "canceled"
		case err != nil:
			status = "failed"
		}
		log.Debug(ctx, "Dependency operation finished", slog.Duration("elapsed", time.Since(started)), slog.String("status", status))
	}
}
