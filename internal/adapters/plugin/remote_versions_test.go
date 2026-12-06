package plugin

import (
	"context"
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	plugingeneratorv1 "github.com/easyp-tech/service/api/easyp/generator/v1"
)

type stubPluginListServer struct {
	plugingeneratorv1.UnimplementedGeneratorAPIServer
	handle func(context.Context, *plugingeneratorv1.PluginsRequest) (*plugingeneratorv1.PluginsResponse, error)
}

func (s *stubPluginListServer) Plugins(ctx context.Context, req *plugingeneratorv1.PluginsRequest) (*plugingeneratorv1.PluginsResponse, error) {
	return s.handle(ctx, req)
}

func startStubPluginListServer(t *testing.T, handle func(context.Context, *plugingeneratorv1.PluginsRequest) (*plugingeneratorv1.PluginsResponse, error)) string {
	t.Helper()
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	server := grpc.NewServer()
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
