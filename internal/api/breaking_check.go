package api

import (
	"errors"
	"fmt"
	"log/slog"

	"github.com/urfave/cli/v2"

	"github.com/easyp-tech/easyp/internal/core"
	"github.com/easyp-tech/easyp/internal/flags"
	"github.com/easyp-tech/easyp/internal/logger"
)

var _ Handler = (*BreakingCheck)(nil)

// BreakingCheck is a handler for breaking command
type BreakingCheck struct{}

var (
	flagAgainstBranchName = &cli.StringFlag{
		Name:       "against",
		Usage:      "set branch to compare with",
		Required:   false,
		HasBeenSet: false,
		Value:      "master",
	}

	flagBreakingCheckRoot = &cli.StringFlag{
		Name:       "root",
		Usage:      "set root directory for file search (default: current working directory)",
		Required:   false,
		HasBeenSet: false,
		Value:      "",
		Aliases:    []string{"r"},
	}

	ErrBreakingCheckIssue = errors.New("has breaking check issue")
)

func (b BreakingCheck) Command() *cli.Command {
	return &cli.Command{
		Name:         "breaking",
		Usage:        "api breaking check",
		UsageText:    "api breaking check",
		Description:  "api breaking check",
		ArgsUsage:    "",
		Category:     "",
		BashComplete: nil,
		Before:       nil,
		After:        nil,
		Action:       b.Action,
		OnUsageError: nil,
		Subcommands:  nil,
		Flags: []cli.Flag{
			flags.Frozen(),
			flags.Config("select a policy config file instead of discovering easyp.yaml"),
			flagLintDirectoryPath,
			flagAgainstBranchName,
			flagBreakingCheckRoot,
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

func (b BreakingCheck) Action(ctx *cli.Context) error {
	log := getLogger(ctx)

	err := b.action(ctx, log)
	if err != nil {
		var e *core.OpenImportFileError
		var g *core.GitRefNotFoundError

		switch {
		case errors.Is(err, ErrBreakingCheckIssue):
			return findingsExit(err)
		case errors.As(err, &e):
			return logAndExit(ctx.Context, log, ExitCodeError, err, "Cannot import file", slog.String("file name", e.FileName))
		case errors.As(err, &g):
			return logAndExit(ctx.Context, log, ExitCodeError, err, "Cannot find git ref", slog.String("ref", g.GitRef))
		case errors.Is(err, core.ErrRepositoryDoesNotExist):
			return logAndExit(ctx.Context, log, ExitCodeError, err, "Repository does not exist in current directory")
		default:
			return err
		}
	}

	return nil
}

func (b BreakingCheck) action(ctx *cli.Context, log logger.Logger) error {
	configPath, projectRoot, breakingCheckRoot, err := resolveRoots(ctx, flagBreakingCheckRoot.Name)
	if err != nil {
		return fmt.Errorf("resolveRoots: %w", err)
	}

	issues, err := b.checkV1Policies(ctx, log, configPath, projectRoot, breakingCheckRoot)
	if err != nil {
		return fmt.Errorf("checkV1Policies: %w", err)
	}

	if len(issues) == 0 {
		return nil
	}

	format := flags.GetFormat(ctx, flags.TextFormat)
	if err := printIssues(
		format,
		outputWriter(ctx),
		issues,
	); err != nil {
		return fmt.Errorf("printLintErrors: %w", err)
	}

	return ErrBreakingCheckIssue
}
