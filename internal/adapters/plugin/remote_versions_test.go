package plugin

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	plugingeneratorv1 "github.com/easyp-tech/service/api/easyp/generator/v1"
)

type stubPluginListServer struct {
	plugingeneratorv1.UnimplementedGeneratorAPIServer
	handle func(context.Context, *plugingeneratorv1.PluginsRequest) (*plugingeneratorv1.PluginsResponse, error)
}

func (s *stubPluginListServer) Plugins(ctx context.Context, req *plugingeneratorv1.PluginsRequest) (*plugingeneratorv1.PluginsResponse, error) {
	return s.handle(ctx, req)
}

func startStubPluginListServer(t *testing.T, handle func(context.Context, *plugingeneratorv1.PluginsRequest) (*plugingeneratorv1.PluginsResponse, error), opts ...grpc.ServerOption) string {
	t.Helper()
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	server := grpc.NewServer(opts...)
	plugingeneratorv1.RegisterGeneratorAPIServer(server, &stubPluginListServer{handle: handle})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	return listener.Addr().String()
}

func TestRemoteVersionResolverPicksHighestSemverAcrossPages(t *testing.T) {
	t.Parallel()

	calls := 0
	addr := startStubPluginListServer(t, func(_ context.Context, req *plugingeneratorv1.PluginsRequest) (*plugingeneratorv1.PluginsResponse, error) {
		calls++
		assert.Equal(t, "protocolbuffers", req.GetGroup())
		assert.Equal(t, "go", req.GetName())
		if req.GetPageToken() == "" {
			return &plugingeneratorv1.PluginsResponse{
				Plugins: []*plugingeneratorv1.PluginInfo{
					{Group: "protocolbuffers", Name: "go", Version: "v1.36.2"},
					{Group: "protocolbuffers", Name: "go", Version: "v1.36.11"},
					{Group: "protocolbuffers", Name: "go", Version: "v2.0.0-rc.1"},
				},
				NextPageToken: "page-2",
			}, nil
		}
		assert.Equal(t, "page-2", req.GetPageToken())
		return &plugingeneratorv1.PluginsResponse{
			Plugins: []*plugingeneratorv1.PluginInfo{
				{Group: "protocolbuffers", Name: "go", Version: "v1.36.9"},
				{Group: "protocolbuffers", Name: "go", Version: "not-a-semver"},
			},
		}, nil
	})

	resolver := NewRemoteVersionResolver()
	got, err := resolver.ResolveLatestVersion(t.Context(), addr+"/protocolbuffers/go")
	require.NoError(t, err)
	assert.Equal(t, "v1.36.11", got)
	assert.Equal(t, 2, calls)
}

func TestRemoteVersionResolverFallsBackToPrereleaseAndHandlesErrors(t *testing.T) {
	t.Parallel()

	addr := startStubPluginListServer(t, func(_ context.Context, req *plugingeneratorv1.PluginsRequest) (*plugingeneratorv1.PluginsResponse, error) {
		if req.GetName() == "pre" {
			return &plugingeneratorv1.PluginsResponse{
				Plugins: []*plugingeneratorv1.PluginInfo{
					{Group: "acme", Name: "pre", Version: "v1.0.0-rc.1"},
					{Group: "acme", Name: "pre", Version: "v1.0.0-rc.10"},
				},
			}, nil
		}
		return &plugingeneratorv1.PluginsResponse{}, nil
	})

	resolver := NewRemoteVersionResolver()

	got, err := resolver.ResolveLatestVersion(t.Context(), addr+"/acme/pre")
	require.NoError(t, err)
	assert.Equal(t, "v1.0.0-rc.10", got)

	_, err = resolver.ResolveLatestVersion(t.Context(), addr+"/acme/missing")
	require.ErrorContains(t, err, "was not found or has no published semver versions")

	_, err = resolver.ResolveLatestVersion(t.Context(), addr+"/onlyone")
	require.ErrorContains(t, err, "must have form <host>/<group>/<name>")
}

func TestRemoteVersionResolverAuthAndTimeout(t *testing.T) {
	type capturedCall struct {
		auth        []string
		deadline    time.Time
		hasDeadline bool
	}

	newHandler := func() (func(context.Context, *plugingeneratorv1.PluginsRequest) (*plugingeneratorv1.PluginsResponse, error), func() []capturedCall, func()) {
		var (
			mu    sync.Mutex
			calls []capturedCall
		)
		handler := func(ctx context.Context, req *plugingeneratorv1.PluginsRequest) (*plugingeneratorv1.PluginsResponse, error) {
			md, _ := metadata.FromIncomingContext(ctx)
			deadline, ok := ctx.Deadline()
			mu.Lock()
			calls = append(calls, capturedCall{
				auth:        append([]string(nil), md.Get(authorizationMetadataKey)...),
				deadline:    deadline,
				hasDeadline: ok,
			})
			mu.Unlock()

			if req.GetPageToken() == "" {
				return &plugingeneratorv1.PluginsResponse{
					Plugins: []*plugingeneratorv1.PluginInfo{
						{Group: "protocolbuffers", Name: "go", Version: "v1.36.2"},
					},
					NextPageToken: "page-2",
				}, nil
			}
			return &plugingeneratorv1.PluginsResponse{
				Plugins: []*plugingeneratorv1.PluginInfo{
					{Group: "protocolbuffers", Name: "go", Version: "v1.36.11"},
				},
			}, nil
		}
		getCalls := func() []capturedCall {
			mu.Lock()
			defer mu.Unlock()
			out := make([]capturedCall, len(calls))
			copy(out, calls)
			return out
		}
		reset := func() {
			mu.Lock()
			calls = nil
			mu.Unlock()
		}
		return handler, getCalls, reset
	}

	handler, getCalls, resetCalls := newHandler()
	plainAddr := startStubPluginListServer(t, handler)
	resolver := NewRemoteVersionResolver()

	t.Run("forwards_EASYP_TOKEN_across_pages_and_uses_30s_default_deadline", func(t *testing.T) {
		resetCalls()
		t.Setenv(envRemoteToken, "  list-secret-token\n")
		t.Setenv(envRemoteTimeout, "")

		before := time.Now()
		gotVersion, err := resolver.ResolveLatestVersion(t.Context(), plainAddr+"/protocolbuffers/go")
		after := time.Now()
		require.NoError(t, err)
		assert.Equal(t, "v1.36.11", gotVersion)

		calls := getCalls()
		require.Len(t, calls, 2)
		for _, call := range calls {
			assert.Equal(t, []string{"Bearer list-secret-token"}, call.auth)
			require.True(t, call.hasDeadline)
			assert.False(t, call.deadline.Before(before.Add(25*time.Second)), "expected ~30s deadline, got %v after start", call.deadline.Sub(before))
			assert.False(t, call.deadline.After(after.Add(32*time.Second)), "expected <=30s deadline, got %v after end", call.deadline.Sub(after))
		}
	})

	t.Run("honors_EASYP_REMOTE_TIMEOUT_override", func(t *testing.T) {
		resetCalls()
		t.Setenv(envRemoteToken, "")
		t.Setenv(envRemoteTimeout, "50s")

		before := time.Now()
		gotVersion, err := resolver.ResolveLatestVersion(t.Context(), plainAddr+"/protocolbuffers/go")
		after := time.Now()
		require.NoError(t, err)
		assert.Equal(t, "v1.36.11", gotVersion)

		calls := getCalls()
		require.Len(t, calls, 2)
		for _, call := range calls {
			assert.Empty(t, call.auth)
			require.True(t, call.hasDeadline)
			assert.False(t, call.deadline.Before(before.Add(45*time.Second)), "expected ~50s deadline, got %v after start", call.deadline.Sub(before))
			assert.False(t, call.deadline.After(after.Add(52*time.Second)), "expected <=50s deadline, got %v after end", call.deadline.Sub(after))
		}
	})

	t.Run("empty_EASYP_TOKEN_sends_no_authorization_header", func(t *testing.T) {
		resetCalls()
		t.Setenv(envRemoteToken, "")
		t.Setenv(envRemoteTimeout, "")

		_, err := resolver.ResolveLatestVersion(t.Context(), plainAddr+"/protocolbuffers/go")
		require.NoError(t, err)

		calls := getCalls()
		require.Len(t, calls, 2)
		for _, call := range calls {
			assert.Empty(t, call.auth)
		}
	})

	t.Run("forwards_EASYP_TOKEN_over_TLS", func(t *testing.T) {
		tlsHandler, getTLSCalls, _ := newHandler()
		serverCreds, certPool := generateLoopbackTestTLS(t)
		tlsAddr := startStubPluginListServer(t, tlsHandler, grpc.Creds(serverCreds))
		tlsResolver := &RemoteVersionResolver{certPool: certPool}

		t.Setenv(envRemoteToken, "tls-list-token")
		t.Setenv(envRemoteTimeout, "")

		gotVersion, err := tlsResolver.ResolveLatestVersion(t.Context(), "https://"+tlsAddr+"/protocolbuffers/go")
		require.NoError(t, err)
		assert.Equal(t, "v1.36.11", gotVersion)

		calls := getTLSCalls()
		require.Len(t, calls, 2)
		for _, call := range calls {
			assert.Equal(t, []string{"Bearer tls-list-token"}, call.auth)
		}
	})

	t.Run("rejects_plaintext_non_loopback_with_token_before_dial", func(t *testing.T) {
		t.Setenv(envRemoteToken, "leaked-secret")
		t.Setenv(envRemoteTimeout, "")

		_, err := resolver.ResolveLatestVersion(t.Context(), "http://plugins.example.com:8080/protocolbuffers/go")
		require.ErrorIs(t, err, errInsecureRemoteToken)
		assert.ErrorContains(t, err, "plugins.example.com:8080")
		assert.NotContains(t, err.Error(), "leaked-secret")
	})
}
