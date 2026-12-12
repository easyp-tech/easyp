package api

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v2"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/easyp-tech/easyp/internal/flags"
)

func newTestBuildApp(stdout, stderr io.Writer) *cli.App {
	cmd := (Build{}).Command()
	cmd.HideHelp = true
	return &cli.App{
		Name:        "easyp",
		HideHelp:    true,
		HideVersion: true,
		Flags:       []cli.Flag{flags.Frozen()},
		Commands:    []*cli.Command{cmd},
		Writer:      stdout,
		ErrWriter:   stderr,
		Metadata:    map[string]any{},
	}
}

func TestBuildFlagValidation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		args            []string
		wantErrContains string
	}{
		{
			name:            "rejects_positional_arguments",
			args:            []string{"easyp", "build", "./proto"},
			wantErrContains: "build accepts flags only",
		},
		{
			name:            "rejects_empty_dir",
			args:            []string{"easyp", "build", "--dir", ""},
			wantErrContains: "--dir must not be empty",
		},
		{
			name:            "rejects_empty_output",
			args:            []string{"easyp", "build", "--output", ""},
			wantErrContains: "--output must not be empty",
		},
		{
			name:            "rejects_empty_output_format",
			args:            []string{"easyp", "build", "--output-format", ""},
			wantErrContains: "--output-format must not be empty",
		},
		{
			name:            "rejects_empty_compression",
			args:            []string{"easyp", "build", "--compression", ""},
			wantErrContains: "--compression must not be empty",
		},
		{
			name:            "rejects_unknown_output_format",
			args:            []string{"easyp", "build", "-o", "out.pb", "--output-format", "yaml"},
			wantErrContains: "unsupported output format",
		},
		{
			name:            "rejects_unknown_compression",
			args:            []string{"easyp", "build", "-o", "out.pb", "--compression", "zstd"},
			wantErrContains: "unsupported compression",
		},
		{
			name:            "rejects_output_format_without_output",
			args:            []string{"easyp", "build", "--output-format", "json"},
			wantErrContains: "require --output",
		},
		{
			name:            "rejects_compression_without_output",
			args:            []string{"easyp", "build", "--compression", "gzip"},
			wantErrContains: "require --output",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			app := newTestBuildApp(&stdout, &stderr)
			err := app.RunContext(t.Context(), tt.args)
			require.ErrorContains(t, err, tt.wantErrContains)
			assert.Empty(t, stdout.Bytes())
		})
	}
}

func TestBuildWithGitDependencyFrozenAndOutputs(t *testing.T) {
	depRepo := filepath.Join(t.TempDir(), "shared")
	writeV1GenerateFixture(t, depRepo, "protobuf.mod", fmt.Sprintf("module %s\nroots proto\n", depRepo))
	writeV1GenerateFixture(t, depRepo, "proto/shared/v1/types.proto", `syntax = "proto3";
package shared.v1;
// Money is a shared value object.
message Money { string currency = 1; int64 amount = 2; }
`)
	runTestGit(t, depRepo, "init", "-q")
	runTestGit(t, depRepo, "add", ".")
	runTestGit(t, depRepo, "-c", "user.name=EasyP Test", "-c", "user.email=test@example.com", "commit", "-qm", "initial")

	appDir := t.TempDir()
	writeV1GenerateFixture(t, appDir, "protobuf.mod", "module example.com/orders\nroots proto\n")
	writeV1GenerateFixture(t, appDir, "proto/orders/v1/order.proto", `syntax = "proto3";
package orders.v1;
import "shared/v1/types.proto";
import "google/protobuf/timestamp.proto";
message Order {
  string id = 1;
  shared.v1.Money total = 2;
  google.protobuf.Timestamp created_at = 3;
}
`)

	t.Setenv("EASYPPATH", filepath.Join(t.TempDir(), "cache"))
	t.Chdir(appDir)

	setupApp := &cli.App{
		HideHelp:    true,
		HideVersion: true,
		Commands:    []*cli.Command{(Get{}).Command()},
		Metadata:    map[string]any{},
	}
	require.NoError(t, setupApp.RunContext(t.Context(), []string{"easyp", "get", depRepo}))

	// Switch to a fresh cold cache and verify --frozen builds from exact lock commit.
	t.Setenv("EASYPPATH", filepath.Join(t.TempDir(), "cold-cache"))

	var stdout, stderr bytes.Buffer
	app := newTestBuildApp(&stdout, &stderr)
	outPB := filepath.Join(appDir, "dist", "orders.pb")
	require.NoError(t, app.RunContext(t.Context(), []string{"easyp", "--frozen", "build", "-o", outPB}))
	assert.Empty(t, stdout.Bytes())

	rawPB, err := os.ReadFile(outPB)
	require.NoError(t, err)
	var fds descriptorpb.FileDescriptorSet
	require.NoError(t, proto.Unmarshal(rawPB, &fds))
	var names []string
	for _, f := range fds.GetFile() {
		names = append(names, f.GetName())
	}
	assert.Equal(t, []string{"shared/v1/types.proto", "google/protobuf/timestamp.proto", "orders/v1/order.proto"}, names)
	assert.NotNil(t, fds.GetFile()[len(fds.GetFile())-1].GetSourceCodeInfo())

	// Verify stdout JSON with --exclude-imports and --exclude-source-info,
	// even when EASYP_FORMAT=text is present in the environment.
	t.Setenv("EASYP_FORMAT", "text")
	stdout.Reset()
	stderr.Reset()
	app = newTestBuildApp(&stdout, &stderr)
	require.NoError(t, app.RunContext(t.Context(), []string{
		"easyp", "build", "--frozen",
		"--exclude-imports", "--exclude-source-info",
		"--output-format", "json", "-o", "-",
	}))
	var jsonFDS descriptorpb.FileDescriptorSet
	require.NoError(t, protojson.Unmarshal(stdout.Bytes(), &jsonFDS))
	assert.Equal(t, 1, bytes.Count(stdout.Bytes(), []byte("\n")))
	require.Len(t, jsonFDS.GetFile(), 1)
	assert.Equal(t, "orders/v1/order.proto", jsonFDS.GetFile()[0].GetName())
	assert.Nil(t, jsonFDS.GetFile()[0].GetSourceCodeInfo())

	// Verify .pb.gz auto-detection.
	outGZ := filepath.Join(appDir, "dist", "orders.pb.gz")
	stdout.Reset()
	app = newTestBuildApp(&stdout, &stderr)
	require.NoError(t, app.RunContext(t.Context(), []string{"easyp", "build", "--frozen", "-o", outGZ}))
	gzFile, err := os.Open(outGZ)
	require.NoError(t, err)
	defer func() { assert.NoError(t, gzFile.Close()) }()
	gzReader, err := gzip.NewReader(gzFile)
	require.NoError(t, err)
	defer func() { assert.NoError(t, gzReader.Close()) }()
	plain, err := io.ReadAll(gzReader)
	require.NoError(t, err)
	assert.Equal(t, rawPB, plain)
}
