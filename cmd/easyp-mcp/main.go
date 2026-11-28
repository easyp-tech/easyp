package main

import (
	"context"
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
	if err := run(ctx, &mcp.StdioTransport{}); err != nil {
		stop()
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
