//go:build !unix

package api

import (
	"context"
	"io"
)

func migrationInput(_ context.Context, reader io.Reader) io.Reader {
	return reader
}
