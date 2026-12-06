package plugin

import (
	"context"
	"crypto/x509"
	"fmt"
	"net/url"
	"strings"

	"golang.org/x/mod/semver"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"

	plugingeneratorv1 "github.com/easyp-tech/service/api/easyp/generator/v1"
)

// RemoteVersionResolver queries an EasyP remote plugin registry for the latest
// published semantic version of a plugin.
type RemoteVersionResolver struct{}

// NewRemoteVersionResolver returns a RemoteVersionResolver backed by gRPC.
func NewRemoteVersionResolver() *RemoteVersionResolver {
	return &RemoteVersionResolver{}
}

// ResolveLatestVersion queries the remote plugin registry at remote (without a
// trailing :version tag) and returns the highest published semantic version,
// preferring stable releases over prereleases.
func (r *RemoteVersionResolver) ResolveLatestVersion(ctx context.Context, remote string) (string, error) {
	host, group, name, err := parseRemotePluginIdentity(remote)
	if err != nil {
		return "", err
	}

	timeout, err := remoteTimeout()
	if err != nil {
		return "", err
	}

	ctxWithTimeout, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	useTLS := useRemoteTLS(remote, host)
	var transportCreds credentials.TransportCredentials
	if useTLS {
		pool, err := x509.SystemCertPool()
		if err != nil {
			return "", fmt.Errorf("failed to get system cert pool: %w", err)
		}
		transportCreds = credentials.NewClientTLSFromCert(pool, "")
	} else {
		transportCreds = insecure.NewCredentials()
	}

	conn, err := grpc.NewClient(
		dialTarget(host, useTLS),
		grpc.WithTransportCredentials(transportCreds),
	)
	if err != nil {
		return "", fmt.Errorf("failed to connect to plugin registry %s: %w", host, err)
	}
	defer func() { _ = conn.Close() }()

	client := plugingeneratorv1.NewGeneratorAPIClient(conn)

	var bestStable, bestPrerelease string
	seenTokens := make(map[string]struct{})
	var pageToken string
	for {
		req := &plugingeneratorv1.PluginsRequest{
			Group: &group,
			Name:  &name,
		}
		if pageToken != "" {
			req.PageToken = &pageToken
		}
		resp, err := client.Plugins(ctxWithTimeout, req)
		if err != nil {
			return "", fmt.Errorf("query plugin versions for %s/%s on %s: %w", group, name, host, err)
		}
		for _, info := range resp.GetPlugins() {
			v := strings.TrimSpace(info.GetVersion())
			if !semver.IsValid(v) {
				continue
			}
			if semver.Prerelease(v) == "" {
				if bestStable == "" || semver.Compare(v, bestStable) > 0 {
					bestStable = v
				}
			} else {
				if bestPrerelease == "" || semver.Compare(v, bestPrerelease) > 0 {
					bestPrerelease = v
				}
			}
		}
		next := strings.TrimSpace(resp.GetNextPageToken())
		if next == "" {
			break
		}
		if _, dup := seenTokens[next]; dup {
			return "", fmt.Errorf("plugin registry %s returned repeating page token while listing %s/%s", host, group, name)
		}
		seenTokens[next] = struct{}{}
		pageToken = next
	}

	if bestStable != "" {
		return bestStable, nil
	}
	if bestPrerelease != "" {
		return bestPrerelease, nil
	}
	return "", fmt.Errorf("remote plugin %q was not found or has no published semver versions on %s", group+"/"+name, host)
}

func parseRemotePluginIdentity(remote string) (host, group, name string, err error) {
	normalized := remote
	if !hasScheme(remote, "http://") && !hasScheme(remote, "https://") {
		normalized = "http://" + remote
	}
	parsed, err := url.Parse(normalized)
	if err != nil || parsed.Host == "" {
		return "", "", "", fmt.Errorf("remote plugin %q must have form <host>/<group>/<name>", remote)
	}
	cleanPath := strings.TrimPrefix(parsed.Path, "/")
	parts := strings.Split(cleanPath, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", "", fmt.Errorf("remote plugin %q must have form <host>/<group>/<name>", remote)
	}
	return parsed.Host, parts[0], parts[1], nil
}
