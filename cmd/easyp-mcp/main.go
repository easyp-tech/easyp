package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/easyp-tech/easyp/internal/api"
	"github.com/easyp-tech/easyp/internal/version"
	"github.com/easyp-tech/easyp/mcp/easypconfig"
)

func newServer() *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "easypconfig", Version: version.System()}, nil)
	easypconfig.RegisterTool(server)
	return server
}

func run(ctx context.Context, transport mcp.Transport) error {
	return newServer().Run(ctx, transport)
}

func main() {
	if code := runMain(); code != api.ExitCodeOK {
		os.Exit(code)
	}
}

func runMain() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		stop()
	}()
	return runCLI(ctx, os.Args, &mcp.StdioTransport{}, os.Stdout, os.Stderr)
}

func runCLI(ctx context.Context, args []string, transport mcp.Transport, stdout, stderr io.Writer) int {
	if stdout == nil {
		stdout = os.Stdout
	}
	if stderr == nil {
		stderr = os.Stderr
	}
	if len(args) > 1 {
		switch args[1] {
		case "-v", "--version":
			if len(args) == 2 {
				_, _ = fmt.Fprintf(stdout, "easyp-mcp version %s\n", version.System())
				return api.ExitCodeOK
			}
		case "-h", "--help":
			if len(args) == 2 {
				printUsage(stdout)
				return api.ExitCodeOK
			}
		}
		_, _ = fmt.Fprintf(stderr, "easyp-mcp: unknown arguments %v (run 'easyp-mcp --help' for usage)\n", args[1:])
		return api.ExitCodeError
	}
	if err := run(ctx, transport); err != nil {
		if ctx != nil && ctx.Err() != nil && errors.Is(err, context.Canceled) {
			return api.ExitCodeInterrupted
		}
		_, _ = fmt.Fprintln(stderr, err)
		return api.ExitCodeError
	}
	return api.ExitCodeOK
}

func printUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, `easyp-mcp - EasyP v1 configuration reference MCP server (stdio)

Usage:
  easyp-mcp [--version] [--help]

Description:
  Runs a Model Context Protocol (MCP) server over stdio exposing the
  easyp_config_describe tool for easyp.yaml, easyp.gen.yaml, protobuf.mod,
  and protobuf.lock.

Flags:
  -h, --help     Show this help message and exit
  -v, --version  Print version information and exit
`)
}
