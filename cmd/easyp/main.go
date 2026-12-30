package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/samber/lo"
	"github.com/urfave/cli/v2"

	"github.com/easyp-tech/easyp/internal/api"
	"github.com/easyp-tech/easyp/internal/flags"
	"github.com/easyp-tech/easyp/internal/logger"
	"github.com/easyp-tech/easyp/internal/version"
)

func initLogger(isDebug bool, w io.Writer) logger.Logger {
	if w == nil {
		w = os.Stderr
	}
	// use info as default level
	level := slog.LevelInfo

	if isDebug {
		level = slog.LevelDebug
	}

	return logger.New(slog.New(
		slog.NewTextHandler(
			w,
			&slog.HandlerOptions{
				AddSource: false,
				Level:     level,
			},
		),
	))
}

func main() {
	if code := runCLI(os.Args); code != api.ExitCodeOK {
		os.Exit(code)
	}
}

func runCLI(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		// Restore default signal handling so a second signal terminates immediately.
		stop()
	}()
	return runCLIWithWriters(ctx, args, os.Stdout, os.Stderr)
}

func runCLIWithWriters(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if ctx == nil {
		ctx = context.Background()
	}
	app := newApp()
	app.Writer = stdout
	app.ErrWriter = stderr
	if err := app.RunContext(ctx, args); err != nil {
		return handleCLIError(ctx, err, stderr)
	}
	return api.ExitCodeOK
}

func handleCLIError(ctx context.Context, err error, stderr io.Writer) int {
	if stderr == nil {
		stderr = os.Stderr
	}
	if ctx != nil && ctx.Err() != nil && errors.Is(err, context.Canceled) {
		return api.ExitCodeInterrupted
	}
	var exitErr *api.ExitError
	if errors.As(err, &exitErr) {
		if !exitErr.Silent && exitErr.Error() != "" {
			_, _ = fmt.Fprintln(stderr, exitErr.Error())
		}
		return exitErr.ExitCode()
	}
	// Only the command can request a custom exit code. A wrapped Git
	// *exec.ExitError also satisfies cli.ExitCoder and would hide the diagnostic.
	if cliExit, ok := err.(cli.ExitCoder); ok { //nolint:errorlint // Intentionally inspect only the top-level error.
		if cliExit.Error() != "" {
			_, _ = fmt.Fprintln(stderr, cliExit.Error())
		}
		return cliExit.ExitCode()
	}
	log.New(stderr, "", log.LstdFlags).Print(err)
	return api.ExitCodeError
}

func newApp() *cli.App {
	return &cli.App{
		Name:        "easyp",
		HelpName:    "easyp",
		Usage:       "modern Protocol Buffers toolkit",
		UsageText:   "easyp [global options] command [command options]",
		Version:     version.System(),
		Description: "Manage protobuf dependencies, lint APIs, generate code, and check compatibility.",
		Commands: buildCommand(
			api.Build{},
			api.Lint{},
			api.Mod{},
			api.Get{},
			api.Completion{},
			api.Init{},
			api.Migrate{},
			api.Generate{},
			api.LsFiles{},
			api.SchemaGen{},
			api.Validate{},
			api.BreakingCheck{},
			api.LSP{},
		),
		Flags: []cli.Flag{
			flags.Frozen(),
			flags.DebugMode,
			flags.Format,
		},
		// Keep process termination centralized in main so defers run and CLI
		// exit codes remain directly testable in-process.
		ExitErrHandler: func(*cli.Context, error) {},
		Before: func(ctx *cli.Context) error {
			appLogger := initLogger(ctx.Bool(flags.DebugMode.Name), ctx.App.ErrWriter)
			ctx.App.Metadata = map[string]interface{}{
				"logger": appLogger,
			}
			return nil
		},
		EnableBashCompletion: true,
	}
}

func buildCommand(handlers ...api.Handler) []*cli.Command {
	return lo.Map(handlers, func(handler api.Handler, _ int) *cli.Command {
		return handler.Command()
	})
}
