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

	"github.com/easyp-tech/easyp/internal/api"
	v1 "github.com/easyp-tech/easyp/internal/config/v1"
	"github.com/easyp-tech/easyp/internal/version"
	"github.com/easyp-tech/easyp/mcp/easypconfig"
)

func TestRunCLIFlagsAndExitCodes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		args           []string
		wantCode       int
		wantStdoutPart string
		wantStderrPart string
	}{
		{
			name:           "long version flag",
			args:           []string{"easyp-mcp", "--version"},
			wantCode:       api.ExitCodeOK,
			wantStdoutPart: "easyp-mcp version " + version.System(),
		},
		{
			name:           "short version flag",
			args:           []string{"easyp-mcp", "-v"},
			wantCode:       api.ExitCodeOK,
			wantStdoutPart: "easyp-mcp version " + version.System(),
		},
		{
			name:           "long help flag",
			args:           []string{"easyp-mcp", "--help"},
			wantCode:       api.ExitCodeOK,
			wantStdoutPart: "easyp_config_describe",
		},
		{
			name:           "short help flag",
			args:           []string{"easyp-mcp", "-h"},
			wantCode:       api.ExitCodeOK,
			wantStdoutPart: "Usage:",
		},
		{
			name:           "unknown flag exits with usage error",
			args:           []string{"easyp-mcp", "--unknown"},
			wantCode:       api.ExitCodeError,
			wantStderrPart: "unknown arguments",
		},
		{
			name:           "extra positional argument exits with usage error",
			args:           []string{"easyp-mcp", "--version", "extra"},
			wantCode:       api.ExitCodeError,
			wantStderrPart: "unknown arguments",
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer
			code := runCLI(context.Background(), tt.args, nil, &stdout, &stderr)
			assert.Equal(t, tt.wantCode, code)
			if tt.wantStdoutPart != "" {
				assert.Contains(t, stdout.String(), tt.wantStdoutPart)
				assert.Empty(t, stderr.String())
			}
			if tt.wantStderrPart != "" {
				assert.Contains(t, stderr.String(), tt.wantStderrPart)
				assert.Empty(t, stdout.String())
			}
		})
	}
}

func TestRunCLIInterruptedReturns130(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	clientToServerR, clientToServerW := io.Pipe()
	defer func() {
		_ = clientToServerR.Close()
		_ = clientToServerW.Close()
	}()
	serverToClientR, serverToClientW := io.Pipe()
	defer func() {
		_ = serverToClientR.Close()
		_ = serverToClientW.Close()
	}()

	var stdout, stderr bytes.Buffer
	code := runCLI(ctx, []string{"easyp-mcp"}, &mcp.IOTransport{
		Reader: clientToServerR,
		Writer: serverToClientW,
	}, &stdout, &stderr)
	assert.Equal(t, api.ExitCodeInterrupted, code)
	assert.Empty(t, stderr.String())
}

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
