//go:build !unix && !windows

package api

import (
	"context"
	"io"
)

func migrationInput(_ context.Context, reader io.Reader) io.Reader {
	return reader
}
