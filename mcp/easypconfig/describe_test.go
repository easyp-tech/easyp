package easypconfig

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "github.com/easyp-tech/easyp/internal/config/v1"
)

func TestDescribeV1Files(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		input      DescribeInput
		wantFile   string
		wantPath   string
		wantField  string
		wantSchema bool
	}{
		{name: "default policy", input: DescribeInput{Path: "$.linters.default"}, wantFile: v1.PolicyFile, wantPath: "linters.default", wantField: "linters.default", wantSchema: true},
		{name: "generator plugin", input: DescribeInput{File: v1.GenerateFile, Path: "plugins[3].out"}, wantFile: v1.GenerateFile, wantPath: "plugins[].out", wantField: "plugins[].out", wantSchema: true},
		{name: "generation source paths", input: DescribeInput{File: v1.GenerateFile, Path: "generate.paths"}, wantFile: v1.GenerateFile, wantPath: "generate.paths", wantField: "generate.paths", wantSchema: true},
		{name: "plugin binary path", input: DescribeInput{File: v1.GenerateFile, Path: "plugins[0].path"}, wantFile: v1.GenerateFile, wantPath: "plugins[].path", wantField: "plugins[].path", wantSchema: true},
		{name: "custom plugin command", input: DescribeInput{File: v1.GenerateFile, Path: "plugins[0].command"}, wantFile: v1.GenerateFile, wantPath: "plugins[].command", wantField: "plugins[].command", wantSchema: true},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := Describe(tt.input)

			require.NoError(t, err)
			assert.Equal(t, "v1", got.SchemaVersion)
			assert.Equal(t, tt.wantFile, got.File)
			assert.Equal(t, tt.wantPath, got.SelectedPath)
			assert.Contains(t, fieldPaths(got.Fields), tt.wantField)
			if tt.wantSchema {
				assert.NotEmpty(t, got.Schema)
			} else {
				assert.Empty(t, got.Schema)
			}
		})
	}
}

func TestDescribeRejectsUnknownSelection(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input DescribeInput
		want  string
	}{
		{name: "unknown file", input: DescribeInput{File: "buf.yaml"}, want: "unknown config file"},
		{name: "filesystem paths are not formats", input: DescribeInput{File: "/tmp/protobuf.mod"}, want: "unknown config file"},
		{name: "legacy lock is not a current format", input: DescribeInput{File: "easyp.lock"}, want: "unknown config file"},
		{name: "removed v0 path", input: DescribeInput{File: v1.GenerateFile, Path: "generate.inputs"}, want: "unknown path"},
		{name: "unknown policy field", input: DescribeInput{Path: "lint.use"}, want: "unknown path"},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := Describe(tt.input)

			require.ErrorContains(t, err, tt.want)
		})
	}
}

func TestDescribeNotesForReservedFields(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		file string
		path string
		want string
	}{
		{name: "package filter", file: v1.GenerateFile, path: "generate.packages", want: "exact protobuf packages"},
		{name: "path filter", file: v1.GenerateFile, path: "generate.paths", want: "literal module-relative"},
		{name: "linter inheritance", file: v1.PolicyFile, path: "linters.extends", want: "declared-module#policy-path"},
		{name: "lint ignore matching", file: v1.PolicyFile, path: "linters.ignore", want: "relative to the easyp.yaml"},
		{name: "issue path matching", file: v1.PolicyFile, path: "linters.exclude_rules[0].path", want: "relative to the easyp.yaml"},
		{name: "breaking ignore matching", file: v1.PolicyFile, path: "breaking.ignore", want: "relative to the easyp.yaml"},
		{name: "breaking unstable", file: v1.PolicyFile, path: "breaking.ignore_unstable", want: "both comparison revisions"},
		{name: "breaking inheritance", file: v1.PolicyFile, path: "breaking.extends", want: "declared-module#policy-path"},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := Describe(DescribeInput{File: tt.file, Path: tt.path})

			require.NoError(t, err)
			require.Len(t, got.Fields, 1)
			assert.Contains(t, strings.Join(got.Notes, " "), tt.want)
			assert.Contains(t, strings.Join(got.Fields[0].Notes, " "), tt.want)
		})
	}
}

func TestDescribeGenerationPathsExplainsSelectionAndPluginOptions(t *testing.T) {
	t.Parallel()

	got, err := Describe(DescribeInput{File: v1.GenerateFile, Path: "generate.paths"})

	require.NoError(t, err)
	require.Len(t, got.Fields, 1)
	assert.Contains(t, got.Fields[0].Description, "intersected with generate.packages")
	notes := strings.Join(got.Notes, " ")
	for _, contract := range []string{"component-bounded", "even without plugins", "Module roots", "imports", "plugins.opts.paths"} {
		assert.Contains(t, notes, contract)
	}
	require.NotEmpty(t, got.Examples)
	assert.Contains(t, got.Examples[0].YAML, "paths: [mcp]")
	assert.Contains(t, got.Examples[0].YAML, "paths=source_relative")
}

func TestDescribeModuleScopedSourceSelectors(t *testing.T) {
	t.Parallel()
	got, err := Describe(DescribeInput{File: v1.GenerateFile, Path: "generate.modules[0].paths"})
	require.NoError(t, err)
	assert.Equal(t, "generate.modules[].paths", got.SelectedPath)
	require.Len(t, got.Fields, 1)
	assert.Contains(t, got.Fields[0].Description, "relative to the selected module directory")
	assert.Contains(t, got.Fields[0].Description, "in this module")
	assert.Equal(t, "array", got.Schema["type"])
}

func TestDescribeUsesGeneratedSchema(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		file string
		key  string
	}{
		{name: "policy", file: v1.PolicyFile, key: "easyp"},
		{name: "generator", file: v1.GenerateFile, key: "easyp.gen"},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := Describe(DescribeInput{File: tt.file})
			require.NoError(t, err)
			raw, err := v1.SchemaJSON(tt.key)
			require.NoError(t, err)
			var want map[string]any
			require.NoError(t, json.Unmarshal(raw, &want))

			assert.Equal(t, want, got.Schema)
		})
	}
}

func TestFieldDescriptionsMatchSchema(t *testing.T) {
	t.Parallel()

	for _, file := range []string{v1.PolicyFile, v1.GenerateFile} {
		file := file
		t.Run(file, func(t *testing.T) {
			t.Parallel()

			index, err := SchemaByPathFor(file)

			require.NoError(t, err)
			for path := range descriptions[file] {
				assert.Contains(t, index, path)
			}
		})
	}
}

func TestDescribeOptionsAndIndependentResults(t *testing.T) {
	t.Parallel()

	falseValue := false
	withoutDetails, err := Describe(DescribeInput{File: v1.GenerateFile, Path: "plugins", IncludeSchema: &falseValue, IncludeFields: &falseValue, IncludeExamples: &falseValue})
	require.NoError(t, err)
	assert.Empty(t, withoutDetails.Schema)
	assert.Empty(t, withoutDetails.Fields)
	assert.Empty(t, withoutDetails.Examples)

	withoutChildren, err := Describe(DescribeInput{File: v1.GenerateFile, Path: "plugins", IncludeChildren: &falseValue})
	require.NoError(t, err)
	assert.NotContains(t, fieldPaths(withoutChildren.Fields), "plugins[].out")

	first, err := Describe(DescribeInput{File: v1.GenerateFile, Path: "plugins[].out"})
	require.NoError(t, err)
	first.Schema["type"] = "mutated"
	second, err := Describe(DescribeInput{File: v1.GenerateFile, Path: "plugins[].out"})
	require.NoError(t, err)
	assert.Equal(t, "string", second.Schema["type"])
}

func TestDescribeExamplesAreValidV1(t *testing.T) {
	t.Parallel()

	for _, file := range []string{v1.PolicyFile, v1.GenerateFile} {
		file := file
		t.Run(file, func(t *testing.T) {
			t.Parallel()

			got, err := Describe(DescribeInput{File: file})
			require.NoError(t, err)
			require.NotEmpty(t, got.Examples)
			for _, example := range got.Examples {
				switch file {
				case v1.PolicyFile:
					assert.Empty(t, v1.ValidatePolicyYAML([]byte(example.YAML)), example.Title)
					_, err = v1.ParsePolicy(strings.NewReader(example.YAML))
				case v1.GenerateFile:
					assert.Empty(t, v1.ValidateGenerateYAML([]byte(example.YAML)), example.Title)
					_, err = v1.ParseGenerate(strings.NewReader(example.YAML))
				}
				require.NoError(t, err, example.Title)
			}
		})
	}
}

func TestRegisterToolViaMCP(t *testing.T) {
	t.Parallel()

	server := mcp.NewServer(&mcp.Implementation{Name: "easyp-test", Version: "v1"}, nil)
	RegisterTool(server)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(context.Background(), serverTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, serverSession.Close()) })

	client := mcp.NewClient(&mcp.Implementation{Name: "easyp-test-client", Version: "v1"}, nil)
	clientSession, err := client.Connect(context.Background(), clientTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, clientSession.Close()) })

	listed, err := clientSession.ListTools(context.Background(), nil)
	require.NoError(t, err)
	require.Len(t, listed.Tools, 1)
	assert.Equal(t, ToolName, listed.Tools[0].Name)

	response, err := clientSession.CallTool(context.Background(), &mcp.CallToolParams{
		Name: ToolName, Arguments: map[string]any{"file": v1.GenerateFile, "path": "plugins[0].out"},
	})
	require.NoError(t, err)
	require.False(t, response.IsError)
	data, err := json.Marshal(response.StructuredContent)
	require.NoError(t, err)
	var described DescribeOutput
	require.NoError(t, json.NewDecoder(bytes.NewReader(data)).Decode(&described))
	assert.Equal(t, v1.GenerateFile, described.File)
	assert.Equal(t, "plugins[].out", described.SelectedPath)

	invalid, err := clientSession.CallTool(context.Background(), &mcp.CallToolParams{
		Name: ToolName, Arguments: map[string]any{"file": v1.GenerateFile, "path": "generate.inputs"},
	})
	require.NoError(t, err)
	assert.True(t, invalid.IsError)
}

func fieldPaths(fields []FieldDoc) []string {
	paths := make([]string, 0, len(fields))
	for _, field := range fields {
		paths = append(paths, field.Path)
	}
	return paths
}

func TestDescribeLintSelectionMatchesExecutableRules(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"linters.enable", "linters.disable", "linters.exclude_rules[].linters"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			got, err := Describe(DescribeInput{File: v1.PolicyFile, Path: path})
			require.NoError(t, err)
			items, ok := got.Schema["items"].(map[string]any)
			require.True(t, ok)
			values, ok := items["enum"].([]any)
			require.True(t, ok)
			assert.Contains(t, values, "ENUM_VALUE_PREFIX")
			assert.Contains(t, values, "STANDARD")
			assert.NotContains(t, values, "DEFAULT")
			assert.Contains(t, values, "UNARY_RPC")
			assert.Contains(t, values, "PACKAGE_NO_IMPORT_CYCLE")
		})
	}
	got, err := Describe(DescribeInput{File: v1.PolicyFile, Path: "linters.default"})
	require.NoError(t, err)
	require.Len(t, got.Fields, 1)
	assert.Equal(t, []string{"NONE", "MINIMAL", "BASIC", "STANDARD", "COMMENTS"}, got.Fields[0].AllowedValues)
}
