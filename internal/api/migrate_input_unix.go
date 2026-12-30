//go:build unix

package api

import (
	"context"
	"errors"
	"fmt"
	"io"

	"golang.org/x/sys/unix"
)

type terminalInput struct {
	ctx    context.Context
	reader io.Reader
	fd     int32
}

func migrationInput(ctx context.Context, reader io.Reader) io.Reader {
	file, ok := reader.(interface{ Fd() uintptr })
	if !ok {
		return reader
	}
	return terminalInput{ctx: ctx, reader: reader, fd: int32(file.Fd())}
}

// Poll before each buffered read. Canonical terminals become readable on
// complete lines or EOF. SIGINT cancels the context without supplying a line.
func (in terminalInput) Read(buf []byte) (int, error) {
	fds := []unix.PollFd{{Fd: in.fd, Events: unix.POLLIN}}
	for {
		if err := in.ctx.Err(); err != nil {
			return 0, err
		}
		n, err := unix.Poll(fds, 100)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return 0, fmt.Errorf("Poll: %w", err)
		}
		if n > 0 {
			if err := in.ctx.Err(); err != nil {
				return 0, err
			}
			return in.reader.Read(buf)
		}
	}
}
