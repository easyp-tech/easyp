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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		stop()
	}()
	if err := run(ctx, &mcp.StdioTransport{}); err != nil {
		stop()
		if ctx.Err() != nil && errors.Is(err, context.Canceled) {
			return
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
