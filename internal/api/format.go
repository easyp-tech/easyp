package api

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"unicode"

	"github.com/urfave/cli/v2"

	"github.com/easyp-tech/easyp/internal/format"
)

// Format prints .proto files formatted like the pinned reference buf format.
type Format struct{}

var _ Handler = (*Format)(nil)

var (
	flagFormatDiff = &cli.BoolFlag{
		Name:    "diff",
		Aliases: []string{"d"},
		Usage: "print a unified diff of the changes instead of the formatted files (needs a diff program in PATH); " +
			"with --write or --output the files are written as well",
	}
	flagFormatWrite = &cli.BoolFlag{
		Name:    "write",
		Aliases: []string{"w"},
		Usage:   "rewrite files in place; already formatted files are not touched",
	}
	flagFormatOutput = &cli.StringFlag{
		Name:      "output",
		Aliases:   []string{"o"},
		Usage:     "write the result to a .proto file or a directory instead of stdout (\"-\")",
		Value:     "-",
		TakesFile: true,
	}
	flagFormatExitCode = &cli.BoolFlag{
		Name:  "exit-code",
		Usage: "exit with 1 if any file was not already formatted",
	}
	flagFormatPath = &cli.StringSliceFlag{
		Name:  "path",
		Usage: "limit a directory input to these files or directories; repeatable",
	}
	flagFormatExcludePath = &cli.StringSliceFlag{
		Name:  "exclude-path",
		Usage: "exclude these files or directories from a directory input; repeatable",
	}
	flagFormatDisableSymlinks = &cli.BoolFlag{
		Name:  "disable-symlinks",
		Usage: "do not follow symlinks when selecting or writing files",
	}
	flagFormatStdinFilepath = &cli.StringFlag{
		Name: "stdin-filepath",
		Usage: "format one .proto file read from stdin and print it to stdout; the path is only used in messages. " +
			"Cannot be used with a path argument, --write, --output, --path or --exclude-path",
	}
)

// Command implements Handler.
func (f Format) Command() *cli.Command {
	return &cli.Command{
		Name:      "format",
		Usage:     "format .proto files like buf format",
		ArgsUsage: "[path]",
		Description: "Prints the formatted .proto files to stdout, or rewrites them with --write. Without a path, " +
			"formats the current directory and skips easyp_vendor, node_modules, hidden directories and nested Git " +
			"repositories unless --path names them; an explicit file or directory is formatted without skipping. " +
			"Flags go before the path. No protobuf.mod, protobuf.lock or network access is needed.",
		Action: f.Action,
		OnUsageError: func(ctx *cli.Context, err error, _ bool) error {
			return failureExit(ctx, err.Error(), err)
		},
		Flags: []cli.Flag{
			flagFormatDiff,
			flagFormatWrite,
			flagFormatOutput,
			flagFormatExitCode,
			flagFormatPath,
			flagFormatExcludePath,
			flagFormatDisableSymlinks,
			flagFormatStdinFilepath,
		},
	}
}

// Action implements Handler.
func (f Format) Action(ctx *cli.Context) error {
	if ctx.NArg() > 1 {
		err := fmt.Errorf("format accepts at most one path, got %d; flags go before the path", ctx.NArg())
		return failureExit(ctx, err.Error(), err)
	}
	root, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("Getwd: %w", err)
	}
	err = format.Run(ctx.Context, format.Options{
		Root:            root,
		Path:            ctx.Args().First(),
		Paths:           ctx.StringSlice(flagFormatPath.Name),
		ExcludePaths:    ctx.StringSlice(flagFormatExcludePath.Name),
		DisableSymlinks: ctx.Bool(flagFormatDisableSymlinks.Name),
		Diff:            ctx.Bool(flagFormatDiff.Name),
		Write:           ctx.Bool(flagFormatWrite.Name),
		Output:          ctx.String(flagFormatOutput.Name),
		ExitCode:        ctx.Bool(flagFormatExitCode.Name),
		StdinFilepath:   ctx.String(flagFormatStdinFilepath.Name),
		Stdin:           ctx.App.Reader,
		Stdout:          ctx.App.Writer,
	})
	var failure *format.Failure
	switch {
	case err == nil:
		return nil
	case errors.Is(err, format.ErrUnformatted):
		return findingsExit(err)
	case errors.Is(err, context.Canceled):
		return loggedExit(ExitCodeInterrupted, err)
	case errors.As(err, &failure):
		return failureExit(ctx, failure.Message, err)
	default:
		return failureExit(ctx, err.Error(), fmt.Errorf("Run: %w", err))
	}
}

// escapeControl escapes control characters other than tab, such as a line
// break in a path or flag name given by the user, so that a failure stays on
// one line.
func escapeControl(message string) string {
	if !strings.ContainsFunc(message, isEscaped) {
		return message
	}
	var b strings.Builder
	for _, r := range message {
		if isEscaped(r) {
			quoted := strconv.QuoteRune(r)
			b.WriteString(quoted[1 : len(quoted)-1])
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func isEscaped(r rune) bool {
	return r != '\t' && unicode.IsControl(r)
}

// failureExit prints message like buf prints a failure, as the only line on
// stderr with control characters escaped, and exits with ExitCodeError.
// Usage errors are printed the same way, without help text.
func failureExit(ctx *cli.Context, message string, err error) error {
	if _, writeErr := fmt.Fprintf(ctx.App.ErrWriter, "Failure: %s\n", escapeControl(message)); writeErr != nil {
		return fmt.Errorf("Fprintf: %w", writeErr)
	}
	return loggedExit(ExitCodeError, err)
}
