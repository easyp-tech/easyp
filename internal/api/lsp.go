package api

import (
	"fmt"
	"os"

	"github.com/urfave/cli/v2"

	"github.com/easyp-tech/easyp/internal/flags"
	"github.com/easyp-tech/easyp/internal/logger"
	"github.com/easyp-tech/easyp/internal/lsp"
)

var _ Handler = (*LSP)(nil)

// LSP is a handler for the language server command.
type LSP struct{}

var flagLSPStdio = &cli.BoolFlag{
	Name:  "stdio",
	Usage: "communicate over standard input/output",
	Value: true,
}

// Command implements Handler.
func (l LSP) Command() *cli.Command {
	return &cli.Command{
		Name:        "lsp",
		Usage:       "run the Protocol Buffers language server",
		UsageText:   "easyp lsp [command options]",
		Description: "Start a JSON-RPC 2.0 Language Server Protocol (LSP) server over stdio for Protocol Buffers workspaces.",
		Action:      l.Action,
		Flags: []cli.Flag{
			flagLSPStdio,
			flags.Config("select a policy config file instead of discovering easyp.yaml"),
		},
	}
}

// Action implements Handler.
func (l LSP) Action(ctx *cli.Context) error {
	if !ctx.Bool(flagLSPStdio.Name) {
		return fmt.Errorf("only --stdio transport is supported")
	}

	configPath, _, err := flags.ExplicitConfig(ctx)
	if err != nil {
		return err
	}

	log := logger.NewNop()
	if ctx.Bool(flags.DebugMode.Name) {
		log = getLogger(ctx)
	}

	cacheDir, _ := getEasypPath(log)

	srv := lsp.NewServer(os.Stdin, outputWriter(ctx), lsp.WorkspaceConfig{
		ConfigPath: configPath,
		CacheDir:   cacheDir,
		Logger:     log,
	})
	return srv.Run(ctx.Context)
}
