package api

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"github.com/urfave/cli/v2"

	"github.com/easyp-tech/easyp/internal/core"
	"github.com/easyp-tech/easyp/internal/flags"
	"github.com/easyp-tech/easyp/internal/logger"
)

var _ Handler = (*Lint)(nil)

// Lint is a handler for lint command.
type Lint struct{}

var (
	flagLintDirectoryPath = &cli.StringFlag{
		Name:       "path",
		Usage:      "set relative path to directory with proto files",
		Required:   true,
		HasBeenSet: true,
		Value:      ".",
		Aliases:    []string{"p"},
	}

	flagLintRoot = &cli.StringFlag{
		Name:       "root",
		Usage:      "set root directory for file search (default: current working directory)",
		Required:   false,
		HasBeenSet: false,
		Value:      "",
		Aliases:    []string{"r"},
	}

	ErrHasLintIssue     = errors.New("has lint issue")
	ErrHasValidateIssue = errors.New("has validate issue")
)

// Command implements Handler.
func (l Lint) Command() *cli.Command {
	return &cli.Command{
		Name:         "lint",
		Aliases:      []string{"l"},
		Usage:        "linting proto files",
		UsageText:    "linting proto files",
		Description:  "linting proto files",
		ArgsUsage:    "",
		Category:     "",
		BashComplete: nil,
		Before:       nil,
		After:        nil,
		Action:       l.Action,
		OnUsageError: nil,
		Subcommands:  nil,
		Flags: []cli.Flag{
			flags.Frozen(),
			flags.Config("select a policy config file instead of discovering easyp.yaml"),
			flagLintDirectoryPath,
			flagLintRoot,
		},
		SkipFlagParsing:        false,
		HideHelp:               false,
		HideHelpCommand:        false,
		Hidden:                 false,
		UseShortOptionHandling: false,
		HelpName:               "help",
		CustomHelpTemplate:     "",
	}
}

// Action implements Handler.
func (l Lint) Action(ctx *cli.Context) error {
	log := getLogger(ctx)

	err := l.action(ctx, log)
	if err != nil {
		var e *core.OpenImportFileError

		switch {
		case errors.Is(err, ErrHasLintIssue):
			return findingsExit(err)
		case errors.As(err, &e):
			return logAndExit(ctx.Context, log, ExitCodeError, err, "Cannot import file", slog.String("file name", e.FileName))
		default:
			return err
		}
	}

	return nil
}

func (l Lint) action(ctx *cli.Context, log logger.Logger) error {
	configPath, projectRoot, lintRoot, err := resolveRoots(ctx, flagLintRoot.Name)
	if err != nil {
		return err
	}
	return l.actionV1(ctx, log, configPath, projectRoot, lintRoot)
}

func printIssues(format string, w io.Writer, issues []core.IssueInfo) error {
	var printer func(io.Writer, []core.IssueInfo) error
	switch format {
	case flags.TextFormat:
		printer = textPrinter
	case flags.JSONFormat:
		printer = jsonPrinter
	default:
		return fmt.Errorf("unsupported format: %s", format)
	}
	// One write per issue is a system call per line on large projects.
	buffered := bufio.NewWriter(w)
	if err := printer(buffered, issues); err != nil {
		return err
	}
	return buffered.Flush()
}

// textPrinter prints the error in text format.
func textPrinter(w io.Writer, issues []core.IssueInfo) error {
	buffer := bytes.NewBuffer(nil)
	for _, issue := range issues {
		buffer.Reset()

		str := fmt.Sprintf("%s:%d:%d:%s %s (%s)",
			issue.Path,
			issue.Position.Line,
			issue.Position.Column,
			issue.SourceName,
			issue.Message,
			issue.RuleName,
		)

		_, _ = buffer.WriteString(str)
		_, _ = buffer.WriteString("\n")
		if _, err := w.Write(buffer.Bytes()); err != nil {
			return fmt.Errorf("w.Write: %w", err)
		}
	}

	return nil
}

// jsonPrinter prints the error in json format.
func jsonPrinter(w io.Writer, issues []core.IssueInfo) error {
	for _, issue := range issues {
		marshalErr := json.NewEncoder(w).Encode(issue)
		if marshalErr != nil {
			return fmt.Errorf("json.NewEncoder.Encode: %w", marshalErr)
		}
	}

	return nil
}
