package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "github.com/easyp-tech/easyp/internal/config/v1"
	"github.com/easyp-tech/easyp/mcp/easypconfig"
)

func TestMCPServerStdioFramingSmoke(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	clientToServerR, clientToServerW := io.Pipe()
	serverToClientR, serverToClientW := io.Pipe()

	serverErrCh := make(chan error, 1)
	go func() {
		serverErrCh <- run(ctx, &mcp.IOTransport{
			Reader: clientToServerR,
			Writer: serverToClientW,
		})
	}()

	client := mcp.NewClient(&mcp.Implementation{Name: "easyp-mcp-smoke-test", Version: "v1"}, nil)
	session, err := client.Connect(ctx, &mcp.IOTransport{
		Reader: serverToClientR,
		Writer: clientToServerW,
	}, nil)
	require.NoError(t, err)

	listed, err := session.ListTools(ctx, nil)
	require.NoError(t, err)
	require.Len(t, listed.Tools, 1)
	assert.Equal(t, easypconfig.ToolName, listed.Tools[0].Name)

	response, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: easypconfig.ToolName,
		Arguments: map[string]any{
			"file": v1.PolicyFile,
			"path": "linters.default",
		},
	})
	require.NoError(t, err)
	require.False(t, response.IsError)

	raw, err := json.Marshal(response.StructuredContent)
	require.NoError(t, err)
	var described easypconfig.DescribeOutput
	require.NoError(t, json.NewDecoder(bytes.NewReader(raw)).Decode(&described))
	assert.Equal(t, v1.PolicyFile, described.File)
	assert.Equal(t, "linters.default", described.SelectedPath)

	require.NoError(t, session.Close())

	select {
	case err := <-serverErrCh:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal("timed out waiting for MCP server to exit after client closed transport")
	}
}
