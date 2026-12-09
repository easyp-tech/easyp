package schemagen

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	yamlvalidator "github.com/Yakwilik/go-yamlvalidator"
	"github.com/stretchr/testify/require"
)

func TestRunWritesSeparateV1SchemasAndAliases(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, Run(Options{OutDir: dir}))
	for _, tc := range []struct {
		name       string
		wantID     string
		wantField  string
		legacyName string
	}{
		{name: "easyp", wantID: "https://easyp.tech/schemas/easyp-v1.schema.json", wantField: "breaking", legacyName: "breaking_check"},
		{name: "easyp.gen", wantID: "https://easyp.tech/schemas/easyp.gen-v1.schema.json", wantField: "plugins", legacyName: "generate"},
		{name: "protobuf.lock", wantID: "https://easyp.tech/schemas/protobuf.lock-v1.schema.json", wantField: "modules", legacyName: "direct"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			versioned, latest := schemaNames(tc.name)
			versionedRaw, err := os.ReadFile(filepath.Join(dir, versioned))
			require.NoError(t, err)
			latestRaw, err := os.ReadFile(filepath.Join(dir, latest))
			require.NoError(t, err)
			require.True(t, bytes.Equal(versionedRaw, latestRaw))
			var document struct {
				Schema     string                     `json:"$schema"`
				ID         string                     `json:"$id"`
				Properties map[string]json.RawMessage `json:"properties"`
			}
			require.NoError(t, json.Unmarshal(versionedRaw, &document))
			require.Equal(t, "https://json-schema.org/draft/2020-12/schema", document.Schema)
			require.Equal(t, tc.wantID, document.ID)
			require.Contains(t, document.Properties, tc.wantField)
			require.NotContains(t, document.Properties, tc.legacyName)
		})
	}
}

func TestGeneratedSchemasValidateConfigRules(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		schema   string
		contents string
		valid    bool
	}{
		{name: "policy settings", schema: "easyp", contents: "linters:\n  settings:\n    UNKNOWN:\n      suffix: BAD\n"},
		{name: "plugin without identity", schema: "easyp.gen", contents: "plugins:\n  - out: gen\n"},
		{name: "plugin with two identities", schema: "easyp.gen", contents: "plugins:\n  - name: go\n    remote: example.com/go:v1.0.0\n    out: gen\n"},
		{name: "managed disable with selector", schema: "easyp.gen", contents: "managed:\n  disable:\n    - module: example.com/repo\n", valid: true},
		{name: "managed disable without selector", schema: "easyp.gen", contents: "managed:\n  disable:\n    - {}\n"},
		{name: "managed disable with conflicting options", schema: "easyp.gen", contents: "managed:\n  disable:\n    - file_option: go_package\n      field_option: json_name\n"},
		{name: "managed override without value", schema: "easyp.gen", contents: "managed:\n  override:\n    - file_option: go_package_prefix\n"},
		{name: "legacy options section rejected", schema: "easyp.gen", contents: "options:\n  go:\n    package_prefix: example.com/gen\n"},
		{name: "valid generator", schema: "easyp.gen", contents: "plugins:\n  - name: go\n    out: gen\n", valid: true},
		{
			name:     "lock unresolved bsr without git",
			schema:   "protobuf.lock",
			contents: "version: v1\nmodules:\n  - source: github.com/acme/parent\n    version: v1.0.0\n    commit: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n    hash: h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\n    bsr:\n      - dependency:\n          module: buf.build/alta/protopatch\n          config: buf.yaml\n        resolution: unresolved\n",
			valid:    true,
		},
		{
			name:     "lock unresolved bsr rejects git",
			schema:   "protobuf.lock",
			contents: "version: v1\nmodules:\n  - source: github.com/acme/parent\n    version: v1.0.0\n    commit: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n    hash: h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\n    bsr:\n      - dependency:\n          module: buf.build/alta/protopatch\n          config: buf.yaml\n        git:\n          module: github.com/alta/protopatch\n          version: v0.5.3\n        resolution: unresolved\n",
		},
		{
			name:     "lock compatibility_snapshot requires git",
			schema:   "protobuf.lock",
			contents: "version: v1\nmodules:\n  - source: github.com/acme/parent\n    version: v1.0.0\n    commit: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n    hash: h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\n    bsr:\n      - dependency:\n          module: buf.build/googleapis/googleapis\n          config: buf.yaml\n        resolution: compatibility_snapshot\n",
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			versioned, _ := schemaNames(tt.schema)
			dir := t.TempDir()
			require.NoError(t, Run(Options{OutDir: dir}))
			rawSchema, err := os.ReadFile(filepath.Join(dir, versioned))
			require.NoError(t, err)
			compiled, err := yamlvalidator.CompileJSONSchema(rawSchema)
			require.NoError(t, err)

			issues := yamlvalidator.NewValidator(compiled).ValidateBytes([]byte(tt.contents))

			require.Equal(t, tt.valid, !issues.HasErrors(), issues.FormatAll(false))
		})
	}
}
