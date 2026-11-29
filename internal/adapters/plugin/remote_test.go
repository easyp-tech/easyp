package plugin

import (
	"context"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/pluginpb"

	plugingeneratorv1 "github.com/easyp-tech/service/api/easyp/generator/v1"

	"github.com/easyp-tech/easyp/internal/logger"
)

func TestRemotePluginTarget(t *testing.T) {
	t.Parallel()

	tests := []struct {
		source  string
		target  string
		name    string
		version string
	}{
		{"localhost:8080/grpc/go:v1.6.2", "passthrough:///localhost:8080", "grpc/go", "v1.6.2"},
		{"http://127.0.0.1:8080/protocolbuffers/go", "passthrough:///127.0.0.1:8080", "protocolbuffers/go", "latest"},
		{"http://plugins.example.com/grpc/go:v1.6.2", "passthrough:///plugins.example.com:80", "grpc/go", "v1.6.2"},
		{"HTTP://plugins.example.com/grpc/go:v1.6.2", "passthrough:///plugins.example.com:80", "grpc/go", "v1.6.2"},
		{"https://plugins.example.com/grpc/go:v1.6.2", "passthrough:///plugins.example.com:443", "grpc/go", "v1.6.2"},
		{"HTTPS://plugins.example.com/grpc/go:v1.6.2", "passthrough:///plugins.example.com:443", "grpc/go", "v1.6.2"},
		{"enterprise.plugins.beta.easyp.tech:443/bufbuild/es:v2.12.0", "passthrough:///enterprise.plugins.beta.easyp.tech:443", "bufbuild/es", "v2.12.0"},
	}

	e := &RemotePluginExecutor{}

	for _, tt := range tests {
		host, name, version, err := e.parsePluginURL(tt.source)
		require.NoError(t, err, tt.source)

		assert.Equal(t, tt.target, dialTarget(host, useRemoteTLS(tt.source, host)), tt.source)
		assert.Equal(t, tt.name, name, tt.source)
		assert.Equal(t, tt.version, version, tt.source)
	}
}

func TestUseRemoteTLS(t *testing.T) {
	t.Parallel()

	tests := []struct {
		source string
		host   string
		want   bool
	}{
		{"localhost:8080/grpc/go:v1.0.0", "localhost:8080", false},
		{"LOCALHOST:8080/grpc/go:v1.0.0", "LOCALHOST:8080", false},
		{"127.0.0.1:8080/grpc/go:v1.0.0", "127.0.0.1:8080", false},
		{"[::1]:8080/grpc/go:v1.0.0", "[::1]:8080", false},
		{"http://plugins.example.com:8080/grpc/go:v1.0.0", "plugins.example.com:8080", false},
		{"HTTP://plugins.example.com/grpc/go:v1.0.0", "plugins.example.com", false},
		{"https://localhost:8080/grpc/go:v1.0.0", "localhost:8080", true},
		{"HTTPS://localhost:8080/grpc/go:v1.0.0", "localhost:8080", true},
		{"https://127.0.0.1:8080/grpc/go:v1.0.0", "127.0.0.1:8080", true},
		{"plugins.easyp.tech/grpc/go:v1.0.0", "plugins.easyp.tech", true},
		{"localhost.evil.com/grpc/go:v1.0.0", "localhost.evil.com", true},
		{"localhost.evil.com:443/grpc/go:v1.0.0", "localhost.evil.com:443", true},
		{"127.0.0.1.evil.com/grpc/go:v1.0.0", "127.0.0.1.evil.com", true},
		{"my-localhost.internal:443/grpc/go:v1.0.0", "my-localhost.internal:443", true},
	}

	for _, tt := range tests {
		assert.Equal(t, tt.want, useRemoteTLS(tt.source, tt.host), "source=%s host=%s", tt.source, tt.host)
	}
}

func TestRemoteTimeoutConfiguration(t *testing.T) {
	t.Run("default", func(t *testing.T) {
		t.Setenv(envRemoteTimeout, "")
		got, err := remoteTimeout()
		require.NoError(t, err)
		assert.Equal(t, defaultRemoteTimeout, got)
	})
	t.Run("custom", func(t *testing.T) {
		t.Setenv(envRemoteTimeout, "2m")
		got, err := remoteTimeout()
		require.NoError(t, err)
		assert.Equal(t, 2*time.Minute, got)
	})
	for _, invalid := range []string{"bad", "0s", "-5s"} {
		t.Run("invalid_"+invalid, func(t *testing.T) {
			t.Setenv(envRemoteTimeout, invalid)
			_, err := remoteTimeout()
			require.ErrorContains(t, err, envRemoteTimeout)
		})
	}
}

type stubGeneratorServer struct {
	plugingeneratorv1.UnimplementedGeneratorAPIServer
	handle func(context.Context, *plugingeneratorv1.GenerateCodeRequest) (*plugingeneratorv1.GenerateCodeResponse, error)
}

func (s *stubGeneratorServer) GenerateCode(ctx context.Context, req *plugingeneratorv1.GenerateCodeRequest) (*plugingeneratorv1.GenerateCodeResponse, error) {
	return s.handle(ctx, req)
}

func TestRemotePluginExecutorLargePayloadAndTimeout(t *testing.T) {
	var listenConfig net.ListenConfig
	listener, err := listenConfig.Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	payload := strings.Repeat("a", 6<<20) // 6 MiB exceeds default 4 MiB gRPC limit
	var delay atomic.Int64
	server := grpc.NewServer(
		grpc.MaxRecvMsgSize(16<<20),
		grpc.MaxSendMsgSize(16<<20),
	)
	plugingeneratorv1.RegisterGeneratorAPIServer(server, &stubGeneratorServer{
		handle: func(ctx context.Context, req *plugingeneratorv1.GenerateCodeRequest) (*plugingeneratorv1.GenerateCodeResponse, error) {
			if d := time.Duration(delay.Load()); d > 0 {
				select {
				case <-time.After(d):
				case <-ctx.Done():
					return nil, status.FromContextError(ctx.Err()).Err()
				}
			}
			return &plugingeneratorv1.GenerateCodeResponse{
				CodeGeneratorResponse: &pluginpb.CodeGeneratorResponse{
					File: []*pluginpb.CodeGeneratorResponse_File{{
						Name:    proto.String("large.pb.go"),
						Content: proto.String(payload),
					}},
				},
			}, nil
		},
	})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.GracefulStop)

	executor := NewRemotePluginExecutor(logger.NewNop())
	source := listener.Addr().String() + "/protocolbuffers/go:v1.36.0"

	t.Run("accepts_payload_over_4MiB", func(t *testing.T) {
		t.Setenv(envRemoteTimeout, "15s")
		req := &pluginpb.CodeGeneratorRequest{
			FileToGenerate: []string{"api.proto"},
			Parameter:      proto.String(strings.Repeat("p", 5<<20)),
		}
		resp, err := executor.Execute(t.Context(), Info{Source: source}, req)
		require.NoError(t, err)
		require.Len(t, resp.GetFile(), 1)
		assert.Equal(t, len(payload), len(resp.GetFile()[0].GetContent()))
	})

	t.Run("honors_EASYP_REMOTE_TIMEOUT", func(t *testing.T) {
		delay.Store(int64(2 * time.Second))
		t.Cleanup(func() { delay.Store(0) })
		t.Setenv(envRemoteTimeout, "150ms")
		_, err := executor.Execute(t.Context(), Info{Source: source}, &pluginpb.CodeGeneratorRequest{})
		require.Error(t, err)
		assert.Equal(t, codes.DeadlineExceeded, status.Code(err))
	})

	t.Run("rejects_invalid_timeout_before_dial", func(t *testing.T) {
		t.Setenv(envRemoteTimeout, "not-a-duration")
		_, err := executor.Execute(t.Context(), Info{Source: source}, &pluginpb.CodeGeneratorRequest{})
		require.ErrorContains(t, err, envRemoteTimeout)
	})
}
