package core

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/pluginpb"

	pluginexecutor "github.com/easyp-tech/easyp/internal/adapters/plugin"
	"github.com/easyp-tech/easyp/internal/logger"
)

func TestPrepareGenerationFilesKeepsClosureAndPluginSelections(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeGenerationSources(t, root, map[string]string{
		"shared.proto":     "syntax=\"proto3\"; package shared; message Shared {}",
		"api/first.proto":  "syntax=\"proto3\"; package api; import \"shared.proto\"; message First { shared.Shared item=1; }",
		"api/second.proto": "syntax=\"proto3\"; package api; message Second {}",
		"unrelated.proto":  "package unrelated; message {",
	})
	executor := &captureExecutor{}
	app := New(Options{Logger: logger.NewNop(), Inputs: Inputs{InputFilesDir: []InputFilesDir{{Root: ".", Path: "."}}}, Plugins: []Plugin{
		{Source: PluginSource{Name: "with-imports"}, WithImports: true},
		{Source: PluginSource{Name: "without-imports"}},
	}})
	app.localExecutor = executor
	plan, err := app.PrepareGenerationFiles(t.Context(), root, []string{"api/first.proto", "api/second.proto"})
	require.NoError(t, err)
	assert.Equal(t, []string{"shared.proto", "api/first.proto", "api/second.proto"}, descriptorNames(plan.DescriptorSet(true).File))
	assert.Equal(t, []string{"api/first.proto", "api/second.proto"}, descriptorNames(plan.DescriptorSet(false).File))
	require.NoError(t, plan.Execute(t.Context()))
	require.Len(t, executor.requests, 2)
	assert.ElementsMatch(t, []string{"api/first.proto", "api/second.proto", "shared.proto"}, executor.requestsBySource["with-imports"].FileToGenerate)
	assert.Equal(t, []string{"api/first.proto", "api/second.proto"}, executor.requestsBySource["without-imports"].FileToGenerate)
	_, err = app.PrepareGenerationFiles(t.Context(), root, []string{"absent.proto"})
	require.ErrorContains(t, err, "outside the module inputs")
	_, err = app.PrepareGenerationFiles(t.Context(), root, nil)
	require.ErrorIs(t, err, ErrEmptyInputFiles)
	_, err = app.PrepareGeneration(t.Context(), root)
	require.Error(t, err)
}

func TestGenerateWithImportsSkipsWellKnownTypes(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeGenerationSources(t, root, map[string]string{
		"shared.proto": `syntax = "proto3"; package shared; message Shared {}`,
		"api/event.proto": `syntax = "proto3";
package api;
import "shared.proto";
import "google/protobuf/timestamp.proto";
import "google/protobuf/duration.proto";
message Event {
  shared.Shared item = 1;
  google.protobuf.Timestamp at = 2;
  google.protobuf.Duration ttl = 3;
}
`,
	})
	executor := &captureExecutor{}
	app := New(Options{
		Logger: logger.NewNop(),
		Inputs: Inputs{InputFilesDir: []InputFilesDir{{Root: ".", Path: "."}}},
		Plugins: []Plugin{
			{Source: PluginSource{Name: "go"}, WithImports: true, Options: map[string][]string{"paths": {"source_relative"}}},
		},
	})
	app.managedMode = ManagedModeConfig{
		GoPackageOnly: true,
		Override:      []ManagedOverrideRule{{FileOption: FileOptionGoPackagePrefix, Value: "github.com/acme/gen"}},
	}
	app.localExecutor = executor

	plan, err := app.PrepareGenerationFiles(t.Context(), root, []string{"api/event.proto"})
	require.NoError(t, err)
	require.NoError(t, plan.Execute(t.Context()))

	req := executor.requestsBySource["go"]
	require.NotNil(t, req)
	assert.ElementsMatch(t, []string{"api/event.proto", "shared.proto"}, req.FileToGenerate)
	assert.Contains(t, descriptorNames(req.ProtoFile), "google/protobuf/timestamp.proto")
	assert.Contains(t, descriptorNames(req.ProtoFile), "google/protobuf/duration.proto")
}

type funcPluginExecutor struct {
	name string
	run  func(context.Context, pluginexecutor.Info, *pluginpb.CodeGeneratorRequest) (*pluginpb.CodeGeneratorResponse, error)
}

func (f funcPluginExecutor) Execute(ctx context.Context, info pluginexecutor.Info, req *pluginpb.CodeGeneratorRequest) (*pluginpb.CodeGeneratorResponse, error) {
	return f.run(ctx, info, req)
}

func (f funcPluginExecutor) GetName() string { return f.name }

func TestGenerateAnchorsConfinementAtOutDirConsistently(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name   string
		outRel string
	}{
		{name: "local_out_symlink", outRel: "gen"},
		{name: "nonlocal_out_symlink", outRel: "../shared-gen"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			parent := t.TempDir()
			root := filepath.Join(parent, "project")
			realOut := filepath.Join(parent, "real-out")
			outside := filepath.Join(parent, "outside")
			require.NoError(t, os.MkdirAll(root, 0o755))
			require.NoError(t, os.MkdirAll(realOut, 0o755))
			require.NoError(t, os.MkdirAll(outside, 0o755))

			outPath := filepath.Join(root, tt.outRel)
			if err := os.Symlink(realOut, outPath); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}

			writeGenerationSources(t, root, map[string]string{
				"api.proto": `syntax = "proto3"; package api; message Api {}`,
			})

			app := New(Options{
				Logger:  logger.NewNop(),
				Inputs:  Inputs{InputFilesDir: []InputFilesDir{{Root: ".", Path: "."}}},
				Plugins: []Plugin{{Source: PluginSource{Name: "stub"}, Out: tt.outRel}},
			})
			app.localExecutor = funcPluginExecutor{
				name: "stub",
				run: func(context.Context, pluginexecutor.Info, *pluginpb.CodeGeneratorRequest) (*pluginpb.CodeGeneratorResponse, error) {
					return &pluginpb.CodeGeneratorResponse{
						File: []*pluginpb.CodeGeneratorResponse_File{{
							Name:    proto.String("sub/ok.txt"),
							Content: proto.String("hello"),
						}},
					}, nil
				},
			}

			plan, err := app.PrepareGeneration(t.Context(), root)
			require.NoError(t, err)
			require.NoError(t, plan.Execute(t.Context()))
			got, err := os.ReadFile(filepath.Join(realOut, "sub", "ok.txt"))
			require.NoError(t, err)
			assert.Equal(t, "hello", string(got))

			// A symlink inside out must still be rejected for both local and non-local out.
			require.NoError(t, os.Symlink(outside, filepath.Join(realOut, "escape")))
			app.localExecutor = funcPluginExecutor{
				name: "stub",
				run: func(context.Context, pluginexecutor.Info, *pluginpb.CodeGeneratorRequest) (*pluginpb.CodeGeneratorResponse, error) {
					return &pluginpb.CodeGeneratorResponse{
						File: []*pluginpb.CodeGeneratorResponse_File{{
							Name:    proto.String("escape/pwn.txt"),
							Content: proto.String("bad"),
						}},
					}, nil
				},
			}
			plan, err = app.PrepareGeneration(t.Context(), root)
			require.NoError(t, err)
			require.Error(t, plan.Execute(t.Context()))
			assert.NoFileExists(t, filepath.Join(outside, "pwn.txt"))
		})
	}
}

func TestGenerateCommandPluginErrorIncludesCommandName(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeGenerationSources(t, root, map[string]string{
		"api.proto": `syntax = "proto3"; package api; message Api {}`,
	})
	app := New(Options{
		Logger:  logger.NewNop(),
		Inputs:  Inputs{InputFilesDir: []InputFilesDir{{Root: ".", Path: "."}}},
		Plugins: []Plugin{{Source: PluginSource{Command: []string{"go", "run", "./tools/gen"}}}},
	})
	app.commandExecutor = funcPluginExecutor{
		name: "CommandPluginExecutor",
		run: func(context.Context, pluginexecutor.Info, *pluginpb.CodeGeneratorRequest) (*pluginpb.CodeGeneratorResponse, error) {
			return &pluginpb.CodeGeneratorResponse{Error: proto.String("broken")}, nil
		},
	}

	plan, err := app.PrepareGeneration(t.Context(), root)
	require.NoError(t, err)
	err = plan.Execute(t.Context())
	require.ErrorContains(t, err, "plugin go run ./tools/gen error: broken")
}
