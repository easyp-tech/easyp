package api

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/urfave/cli/v2"

	"github.com/easyp-tech/easyp/internal/format"
)

// Format prints .proto files formatted like the pinned reference buf format.
type Format struct{}

var _ Handler = (*Format)(nil)

// Command implements Handler.
func (f Format) Command() *cli.Command {
	return &cli.Command{
		Name:      "format",
		Usage:     "format .proto files like buf format",
		ArgsUsage: "[path]",
		Description: "Prints the formatted .proto files to stdout. Without a path, formats the current directory and " +
			"skips easyp_vendor, node_modules, hidden directories and nested Git repositories; an explicit file or " +
			"directory is formatted without skipping. No protobuf.mod, protobuf.lock or network access is needed.",
		Action: f.Action,
	}
}

// Action implements Handler.
func (f Format) Action(ctx *cli.Context) error {
	if ctx.NArg() > 1 {
		err := fmt.Errorf("format accepts at most one path, got %d", ctx.NArg())
		return failureExit(ctx, err.Error(), err)
	}
	root, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("Getwd: %w", err)
	}
	err = format.Run(ctx.Context, format.Options{
		Root:   root,
		Path:   ctx.Args().First(),
		Stdout: ctx.App.Writer,
	})
	var failure *format.Failure
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled):
		return loggedExit(ExitCodeInterrupted, err)
	case errors.As(err, &failure):
		return failureExit(ctx, failure.Message, err)
	default:
		return failureExit(ctx, err.Error(), fmt.Errorf("Run: %w", err))
	}
}

// failureExit prints message like buf prints a failure, as the only line on
// stderr, and exits with ExitCodeError.
func failureExit(ctx *cli.Context, message string, err error) error {
	if _, writeErr := fmt.Fprintf(ctx.App.ErrWriter, "Failure: %s\n", message); writeErr != nil {
		return fmt.Errorf("Fprintf: %w", writeErr)
	}
	return loggedExit(ExitCodeError, err)
}
