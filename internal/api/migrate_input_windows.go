package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"golang.org/x/sys/windows"
)

type terminalInput struct {
	ctx    context.Context
	reader io.Reader
	handle windows.Handle
}

func migrationInput(ctx context.Context, reader io.Reader) io.Reader {
	file, ok := reader.(interface{ Fd() uintptr })
	if !ok {
		return reader
	}
	return terminalInput{ctx: ctx, reader: reader, handle: windows.Handle(file.Fd())}
}

func (in terminalInput) Read(buf []byte) (int, error) {
	if err := in.ctx.Err(); err != nil {
		return 0, err
	}
	done := make(chan struct{})
	stopped := make(chan struct{})
	stop := context.AfterFunc(in.ctx, func() {
		defer close(stopped)
		// Cancellation can race with entering ReadConsole. Retry until
		// Windows sees the pending read or the reader has returned.
		for errors.Is(windows.CancelIoEx(in.handle, nil), windows.ERROR_NOT_FOUND) {
			select {
			case <-done:
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	})
	n, err := in.reader.Read(buf)
	close(done)
	if !stop() {
		<-stopped
	}
	// Ctrl+C can end a console read before Go delivers os.Interrupt.
	// Keep ordinary EOF (Ctrl+Z) distinct from a canceled prompt.
	if errors.Is(err, io.EOF) || errors.Is(err, windows.ERROR_OPERATION_ABORTED) {
		select {
		case <-in.ctx.Done():
		case <-time.After(100 * time.Millisecond):
		}
	}
	if cause := in.ctx.Err(); cause != nil {
		return 0, cause
	}
	if err != nil {
		return n, fmt.Errorf("Read: %w", err)
	}
	return n, nil
}
