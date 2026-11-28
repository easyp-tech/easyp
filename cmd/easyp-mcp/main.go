package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"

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
	if code := runMain(); code != 0 {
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
	if err := run(ctx, &mcp.StdioTransport{}); err != nil {
		if ctx.Err() != nil && errors.Is(err, context.Canceled) {
			return 0
		}
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
