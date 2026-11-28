package plugin

import (
	"context"
	"crypto/x509"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/pluginpb"

	plugingeneratorv1 "github.com/easyp-tech/service/api/easyp/generator/v1"

	"github.com/easyp-tech/easyp/internal/logger"
)

const (
	defaultRemoteTimeout    = 30 * time.Second
	envRemoteTimeout        = "EASYP_REMOTE_TIMEOUT"
	defaultRemoteMaxMsgSize = 256 << 20 // 256 MiB covers large descriptor sets and generated outputs
)

// RemotePluginExecutor executes plugins remotely via gRPC
type RemotePluginExecutor struct {
	logger logger.Logger
}

func (e *RemotePluginExecutor) GetName() string {
	return "RemotePluginExecutor from URL"
}

// NewRemotePluginExecutor creates a new RemotePluginExecutor
func NewRemotePluginExecutor(logger logger.Logger) *RemotePluginExecutor {
	return &RemotePluginExecutor{
		logger: logger,
	}
}

// Execute executes a remote plugin via gRPC
func (e *RemotePluginExecutor) Execute(ctx context.Context, plugin Info, request *pluginpb.CodeGeneratorRequest) (*pluginpb.CodeGeneratorResponse, error) {
	// Парсим URL плагина для извлечения хоста и информации о плагине
	host, pluginName, version, err := e.parsePluginURL(plugin.Source)
	if err != nil {
		return nil, fmt.Errorf("parse plugin URL %s: %w", plugin.Source, err)
	}

	e.logger.Debug(ctx, "executing remote plugin via gRPC",
		slog.String("plugin", plugin.Source),
		slog.String("host", host),
		slog.String("plugin_name", pluginName),
		slog.String("version", version),
	)

	timeout, err := remoteTimeout()
	if err != nil {
		return nil, err
	}

	ctxWithTimeout, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	useTLS := useRemoteTLS(plugin.Source, host)
	var transportCreds credentials.TransportCredentials
	if useTLS {
		pool, err := x509.SystemCertPool()
		if err != nil {
			return nil, fmt.Errorf("failed to get system cert pool: %w", err)
		}

		transportCreds = credentials.NewClientTLSFromCert(pool, "")
	} else {
		transportCreds = insecure.NewCredentials()
	}

	conn, err := grpc.NewClient(
		dialTarget(host, useTLS),
		grpc.WithTransportCredentials(transportCreds),
		grpc.WithDefaultCallOptions(
			grpc.MaxCallRecvMsgSize(defaultRemoteMaxMsgSize),
			grpc.MaxCallSendMsgSize(defaultRemoteMaxMsgSize),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to gRPC server %s: %w", host, err)
	}
	defer func() {
		if err := conn.Close(); err != nil {
			e.logger.Warn(ctx, "failed to close gRPC connection",
				slog.String("plugin", plugin.Source),
				slog.Any("error", err),
			)
		}
	}()

	// Создаем gRPC клиент
	client := plugingeneratorv1.NewGeneratorAPIClient(conn)

	// Формируем информацию о плагине в формате "name:version"
	pluginInfo := fmt.Sprintf("%s:%s", pluginName, version)

	// Подготавливаем параметры плагина
	if parameter, ok := flattenOptions(plugin.Options); ok {
		request.Parameter = proto.String(parameter)
	}

	grpcRequest := &plugingeneratorv1.GenerateCodeRequest{
		CodeGeneratorRequest: request,
		PluginName:           pluginInfo,
	}

	resp, err := client.GenerateCode(ctxWithTimeout, grpcRequest)
	if err != nil {
		return nil, fmt.Errorf("gRPC call failed for plugin %s: %w", plugin.Source, err)
	}

	return resp.CodeGeneratorResponse, nil
}

// dialTarget is the gRPC target for a plugin host: passthrough, so the system
// resolver answers the name when the connection is made. grpc-go's default dns
// resolver queries the nameservers itself, and on a machine whose first one
// does not answer (a VPN's, typically) it waited about twenty seconds on every
// connection, localhost included. A host without a port gets 443 for TLS
// connections and 80 for explicit plaintext connections.
func dialTarget(host string, useTLS bool) string {
	if _, _, err := net.SplitHostPort(host); err != nil {
		defaultPort := "443"
		if !useTLS {
			defaultPort = "80"
		}
		host = net.JoinHostPort(strings.Trim(host, "[]"), defaultPort)
	}

	return "passthrough:///" + host
}

func remoteTimeout() (time.Duration, error) {
	value := strings.TrimSpace(os.Getenv(envRemoteTimeout))
	if value == "" {
		return defaultRemoteTimeout, nil
	}
	duration, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("ParseDuration: %s=%q: %w", envRemoteTimeout, value, err)
	}
	if duration <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration, got %q", envRemoteTimeout, value)
	}
	return duration, nil
}

func hasScheme(value, scheme string) bool {
	return len(value) >= len(scheme) && strings.EqualFold(value[:len(scheme)], scheme)
}

func useRemoteTLS(source, host string) bool {
	if hasScheme(source, "https://") {
		return true
	}
	if hasScheme(source, "http://") {
		return false
	}
	return !isLoopbackHost(host)
}

func isLoopbackHost(host string) bool {
	hostname := host
	if splitHost, _, err := net.SplitHostPort(host); err == nil {
		hostname = splitHost
	}
	hostname = strings.ToLower(strings.Trim(hostname, "[]"))
	if hostname == "localhost" {
		return true
	}
	ip := net.ParseIP(hostname)
	return ip != nil && ip.IsLoopback()
}

// - localhost:8080/python:v1.35
// - http://localhost:8080/python:v1.35
// - https://example.com/python:v1.35
func (e *RemotePluginExecutor) parsePluginURL(pluginURL string) (host, pluginName, version string, err error) {
	normalizedURL := pluginURL
	if !hasScheme(pluginURL, "http://") && !hasScheme(pluginURL, "https://") {
		normalizedURL = "http://" + pluginURL
	}

	parsedURL, err := url.Parse(normalizedURL)
	if err != nil {
		return "", "", "", fmt.Errorf("invalid URL: %w", err)
	}

	host = parsedURL.Host

	path := strings.TrimPrefix(parsedURL.Path, "/")
	if path == "" {
		return "", "", "", fmt.Errorf("plugin name not specified in URL")
	}

	parts := strings.SplitN(path, ":", 2)
	pluginName = parts[0]
	if len(parts) > 1 {
		version = parts[1]
	} else {
		version = "latest"
	}

	if pluginName == "" {
		return "", "", "", fmt.Errorf("plugin name is empty")
	}

	return host, pluginName, version, nil
}
