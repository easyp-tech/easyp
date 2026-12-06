package migration

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	v1 "github.com/easyp-tech/easyp/internal/config/v1"
)

type fakePluginResolver struct {
	versions map[string]string
	calls    map[string]int
}

func (f *fakePluginResolver) ResolveLatestVersion(_ context.Context, remote string) (string, error) {
	if f.calls == nil {
		f.calls = make(map[string]int)
	}
	f.calls[remote]++
	if ver, ok := f.versions[remote]; ok {
		return ver, nil
	}
	return "", fmt.Errorf("remote plugin %q not found", remote)
}

func TestConvertGenerateReportsAllUnpinnedRemotePlugins(t *testing.T) {
	t.Parallel()
	var cfg legacyConfig
	require.NoError(t, yaml.Unmarshal([]byte("generate:\n  plugins:\n    - {remote: registry/go, out: gen}\n    - {remote: registry/go-grpc:latest, out: gen}\n    - {remote: registry/valid:v1.2.3, out: gen}\n    - {remote: registry/validate, out: gen}\n"), &cfg))
	raw, err := convertGenerate(cfg, nil, nil, nil)
	require.Error(t, err)
	require.Nil(t, raw, "invalid plugins must not produce a partial candidate")
	for _, want := range []string{"generate.plugins[0]", "registry/go", "generate.plugins[1]", "registry/go-grpc:latest", "generate.plugins[3]", "registry/validate"} {
		require.ErrorContains(t, err, want)
	}
	require.NotContains(t, err.Error(), "generate.plugins[2]")
}

func TestMigrateRewritesBetaHostAndResolvesUnpinnedRemotePlugins(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	legacy := `lint:
  use: [MINIMAL, BASIC, DEFAULT]
generate:
  inputs:
    - directory: .
  plugins:
    - remote: plugins.beta.easyp.tech/protocolbuffers/go
      out: gen
      opts: {paths: source_relative}
    - remote: plugins.beta.easyp.tech/grpc/go:latest
      out: gen
    - remote: plugins.beta.easyp.tech/grpc-ecosystem/gateway:v2.29.0
      out: gen
    - remote: plugins.easyp.tech/protocolbuffers/go
      out: gen2
`
	writeFixture(t, root, "easyp.yaml", legacy)
	writeFixture(t, root, "a.proto", "syntax = \"proto3\";\npackage acme.v1;\nmessage A {}\n")

	// 1. Offline preview defers easyp.gen.yaml and blocks Apply without contacting the resolver.
	offline, err := Build(t.Context(), Options{Dir: root, Module: "example.com/acme/api"})
	require.NoError(t, err)
	assert.True(t, offline.NeedsLockResolution())
	require.Error(t, offline.Apply())
	warnings := strings.Join(offline.Warnings(), "\n")
	assert.Contains(t, warnings, `host "plugins.beta.easyp.tech" was updated to "plugins.easyp.tech"`)
	assert.Contains(t, warnings, `generate.plugins[0].remote "plugins.easyp.tech/protocolbuffers/go" has no pinned version`)
	assert.Contains(t, warnings, `generate.plugins[1].remote "plugins.easyp.tech/grpc/go" has no pinned version`)
	for _, out := range offline.Outputs() {
		assert.NotEqual(t, v1.GenerateFile, out.Name)
	}

	// 2. With ResolveLock and resolver, unpinned plugins are resolved and deduplicated.
	resolver := &fakePluginResolver{
		versions: map[string]string{
			"plugins.easyp.tech/protocolbuffers/go": "v1.36.11",
			"plugins.easyp.tech/grpc/go":            "v1.6.2",
		},
	}
	resolved, err := Build(t.Context(), Options{
		Dir:            root,
		Module:         "example.com/acme/api",
		ResolveLock:    true,
		PluginResolver: resolver,
	})
	require.NoError(t, err)
	assert.False(t, resolved.NeedsLockResolution())
	assert.Equal(t, 1, resolver.calls["plugins.easyp.tech/protocolbuffers/go"])
	assert.Equal(t, 1, resolver.calls["plugins.easyp.tech/grpc/go"])

	var gen v1.Generate
	require.NoError(t, yaml.Unmarshal(outputContent(t, resolved, v1.GenerateFile), &gen))
	require.Len(t, gen.Plugins, 4)
	assert.Equal(t, "plugins.easyp.tech/protocolbuffers/go", gen.Plugins[0].Remote)
	assert.Equal(t, "v1.36.11", gen.Plugins[0].Version)
	assert.Equal(t, "plugins.easyp.tech/grpc/go", gen.Plugins[1].Remote)
	assert.Equal(t, "v1.6.2", gen.Plugins[1].Version)
	assert.Equal(t, "plugins.easyp.tech/grpc-ecosystem/gateway", gen.Plugins[2].Remote)
	assert.Equal(t, "v2.29.0", gen.Plugins[2].Version)
	assert.Equal(t, "plugins.easyp.tech/protocolbuffers/go", gen.Plugins[3].Remote)
	assert.Equal(t, "v1.36.11", gen.Plugins[3].Version)

	require.NoError(t, resolved.Apply())
}

func TestMigrateReportsAllMissingRemotePluginsTogether(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, root, "easyp.yaml", `generate:
  inputs: [{directory: .}]
  plugins:
    - {remote: plugins.easyp.tech/acme/missing1, out: gen}
    - {remote: plugins.easyp.tech/acme/missing2:latest, out: gen}
`)
	writeFixture(t, root, "a.proto", "syntax = \"proto3\";\npackage acme.v1;\n")

	_, err := Build(t.Context(), Options{
		Dir:            root,
		Module:         "example.com/acme/api",
		ResolveLock:    true,
		PluginResolver: &fakePluginResolver{},
	})
	require.ErrorContains(t, err, "generate.plugins[0]")
	require.ErrorContains(t, err, "generate.plugins[1]")
}
