package plugin

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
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
		assert.Equal(t, 120*time.Second, got)
		assert.Equal(t, defaultRemoteTimeout, got)

		gotVersion, err := remoteVersionTimeout()
		require.NoError(t, err)
		assert.Equal(t, 30*time.Second, gotVersion)
		assert.Equal(t, defaultRemoteVersionTimeout, gotVersion)
	})
	t.Run("custom", func(t *testing.T) {
		t.Setenv(envRemoteTimeout, "2m")
		got, err := remoteTimeout()
		require.NoError(t, err)
		assert.Equal(t, 2*time.Minute, got)

		gotVersion, err := remoteVersionTimeout()
		require.NoError(t, err)
		assert.Equal(t, 2*time.Minute, gotVersion)
	})
	for _, invalid := range []string{"bad", "0s", "-5s"} {
		t.Run("invalid_"+invalid, func(t *testing.T) {
			t.Setenv(envRemoteTimeout, invalid)
			_, err := remoteTimeout()
			require.ErrorContains(t, err, envRemoteTimeout)

			_, err = remoteVersionTimeout()
			require.ErrorContains(t, err, envRemoteTimeout)
		})
	}
}

func TestWithRemoteAuth(t *testing.T) {
	tests := []struct {
		name     string
		host     string
		useTLS   bool
		token    string
		wantAuth []string
		wantErr  error
	}{
		{
			name:     "tls_non_loopback_attaches_bearer_token",
			host:     "plugins.easyp.tech:443",
			useTLS:   true,
			token:    "secret-token",
			wantAuth: []string{"Bearer secret-token"},
		},
		{
			name:     "trims_token_whitespace",
			host:     "plugins.easyp.tech",
			useTLS:   true,
			token:    "  secret-token \n",
			wantAuth: []string{"Bearer secret-token"},
		},
		{
			name:     "plaintext_localhost_allows_token",
			host:     "localhost:8080",
			useTLS:   false,
			token:    "local-token",
			wantAuth: []string{"Bearer local-token"},
		},
		{
			name:     "plaintext_ipv4_loopback_allows_token",
			host:     "127.0.0.1:8080",
			useTLS:   false,
			token:    "local-token",
			wantAuth: []string{"Bearer local-token"},
		},
		{
			name:     "plaintext_ipv6_loopback_allows_token",
			host:     "[::1]:8080",
			useTLS:   false,
			token:    "local-token",
			wantAuth: []string{"Bearer local-token"},
		},
		{
			name:    "plaintext_non_loopback_host_rejected",
			host:    "plugins.example.com:8080",
			useTLS:  false,
			token:   "secret-token",
			wantErr: errInsecureRemoteToken,
		},
		{
			name:    "plaintext_non_loopback_ip_rejected",
			host:    "10.0.0.5:8080",
			useTLS:  false,
			token:   "secret-token",
			wantErr: errInsecureRemoteToken,
		},
		{
			name:    "plaintext_spoofed_localhost_domain_rejected",
			host:    "localhost.evil.com:8080",
			useTLS:  false,
			token:   "secret-token",
			wantErr: errInsecureRemoteToken,
		},
		{
			name:   "empty_token_skips_auth_on_plaintext_non_loopback",
			host:   "plugins.example.com:8080",
			useTLS: false,
			token:  "",
		},
		{
			name:   "whitespace_only_token_skips_auth",
			host:   "plugins.example.com:8080",
			useTLS: false,
			token:  "   \t\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(envRemoteToken, tt.token)

			gotCtx, err := withRemoteAuth(t.Context(), tt.host, tt.useTLS)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.ErrorContains(t, err, tt.host)
				assert.NotContains(t, err.Error(), strings.TrimSpace(tt.token))
				return
			}

			require.NoError(t, err)
			md, _ := metadata.FromOutgoingContext(gotCtx)
			if len(tt.wantAuth) == 0 {
				assert.Empty(t, md.Get(authorizationMetadataKey))
			} else {
				assert.Equal(t, tt.wantAuth, md.Get(authorizationMetadataKey))
			}
		})
	}
}

func generateLoopbackTestTLS(t *testing.T) (credentials.TransportCredentials, *x509.CertPool) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "localhost"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
		DNSNames:              []string{"localhost"},
		IsCA:                  true,
		BasicConstraintsValid: true,
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)

	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)

	pool := x509.NewCertPool()
	pool.AddCert(cert)

	tlsCert := tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  key,
		Leaf:        cert,
	}

	return credentials.NewServerTLSFromCert(&tlsCert), pool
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

func TestRemotePluginExecutorAuthAndDefaultDeadline(t *testing.T) {
	type capturedCall struct {
		auth        []string
		deadline    time.Time
		hasDeadline bool
	}

	startServer := func(t *testing.T, opts ...grpc.ServerOption) (string, func() capturedCall) {
		t.Helper()

		var listenConfig net.ListenConfig
		listener, err := listenConfig.Listen(t.Context(), "tcp", "127.0.0.1:0")
		require.NoError(t, err)
		t.Cleanup(func() { _ = listener.Close() })

		var (
			mu   sync.Mutex
			last capturedCall
		)

		server := grpc.NewServer(opts...)
		plugingeneratorv1.RegisterGeneratorAPIServer(server, &stubGeneratorServer{
			handle: func(ctx context.Context, _ *plugingeneratorv1.GenerateCodeRequest) (*plugingeneratorv1.GenerateCodeResponse, error) {
				md, _ := metadata.FromIncomingContext(ctx)
				deadline, ok := ctx.Deadline()
				mu.Lock()
				last = capturedCall{
					auth:        append([]string(nil), md.Get(authorizationMetadataKey)...),
					deadline:    deadline,
					hasDeadline: ok,
				}
				mu.Unlock()

				return &plugingeneratorv1.GenerateCodeResponse{
					CodeGeneratorResponse: &pluginpb.CodeGeneratorResponse{},
				}, nil
			},
		})
		go func() { _ = server.Serve(listener) }()
		t.Cleanup(server.GracefulStop)

		return listener.Addr().String(), func() capturedCall {
			mu.Lock()
			defer mu.Unlock()
			return last
		}
	}

	plainAddr, getPlainCall := startServer(t)
	executor := NewRemotePluginExecutor(logger.NewNop())

	t.Run("forwards_EASYP_TOKEN_and_uses_120s_default_deadline", func(t *testing.T) {
		t.Setenv(envRemoteToken, "  gen-secret-token\n")
		t.Setenv(envRemoteTimeout, "")

		before := time.Now()
		_, err := executor.Execute(t.Context(), Info{Source: plainAddr + "/protocolbuffers/go:v1.36.0"}, &pluginpb.CodeGeneratorRequest{})
		after := time.Now()
		require.NoError(t, err)

		got := getPlainCall()
		assert.Equal(t, []string{"Bearer gen-secret-token"}, got.auth)
		require.True(t, got.hasDeadline)
		assert.False(t, got.deadline.Before(before.Add(110*time.Second)), "expected ~120s deadline, got %v after start", got.deadline.Sub(before))
		assert.False(t, got.deadline.After(after.Add(122*time.Second)), "expected <=120s deadline, got %v after end", got.deadline.Sub(after))
	})

	t.Run("honors_EASYP_REMOTE_TIMEOUT_override_deadline", func(t *testing.T) {
		t.Setenv(envRemoteToken, "")
		t.Setenv(envRemoteTimeout, "45s")

		before := time.Now()
		_, err := executor.Execute(t.Context(), Info{Source: plainAddr + "/protocolbuffers/go:v1.36.0"}, &pluginpb.CodeGeneratorRequest{})
		after := time.Now()
		require.NoError(t, err)

		got := getPlainCall()
		assert.Empty(t, got.auth)
		require.True(t, got.hasDeadline)
		assert.False(t, got.deadline.Before(before.Add(40*time.Second)), "expected ~45s deadline, got %v after start", got.deadline.Sub(before))
		assert.False(t, got.deadline.After(after.Add(47*time.Second)), "expected <=45s deadline, got %v after end", got.deadline.Sub(after))
	})

	t.Run("empty_EASYP_TOKEN_sends_no_authorization_header", func(t *testing.T) {
		t.Setenv(envRemoteToken, "")
		t.Setenv(envRemoteTimeout, "")

		_, err := executor.Execute(t.Context(), Info{Source: plainAddr + "/protocolbuffers/go:v1.36.0"}, &pluginpb.CodeGeneratorRequest{})
		require.NoError(t, err)

		got := getPlainCall()
		assert.Empty(t, got.auth)
	})

	t.Run("forwards_EASYP_TOKEN_over_TLS", func(t *testing.T) {
		serverCreds, certPool := generateLoopbackTestTLS(t)
		tlsAddr, getTLSCall := startServer(t, grpc.Creds(serverCreds))
		tlsExecutor := &RemotePluginExecutor{
			logger:   logger.NewNop(),
			certPool: certPool,
		}

		t.Setenv(envRemoteToken, "tls-gen-token")
		t.Setenv(envRemoteTimeout, "")

		_, err := tlsExecutor.Execute(t.Context(), Info{Source: "https://" + tlsAddr + "/protocolbuffers/go:v1.36.0"}, &pluginpb.CodeGeneratorRequest{})
		require.NoError(t, err)

		got := getTLSCall()
		assert.Equal(t, []string{"Bearer tls-gen-token"}, got.auth)
	})

	t.Run("rejects_plaintext_non_loopback_with_token_before_dial", func(t *testing.T) {
		t.Setenv(envRemoteToken, "leaked-secret")
		t.Setenv(envRemoteTimeout, "")

		_, err := executor.Execute(t.Context(), Info{Source: "http://plugins.example.com:8080/protocolbuffers/go:v1.36.0"}, &pluginpb.CodeGeneratorRequest{})
		require.ErrorIs(t, err, errInsecureRemoteToken)
		assert.ErrorContains(t, err, "plugins.example.com:8080")
		assert.NotContains(t, err.Error(), "leaked-secret")
	})
}
