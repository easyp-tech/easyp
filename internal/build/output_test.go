package build_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/easyp-tech/easyp/internal/build"
	"github.com/easyp-tech/easyp/internal/logger"
)

func writeDemoFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeTestFile(t, root, "protobuf.mod", "module github.com/acme/demo\nroots proto\n")
	writeTestFile(t, root, "proto/demo/v1/demo.proto", "syntax = \"proto3\";\npackage demo.v1;\nmessage Demo { string id = 1; }\n")
	return root
}

func TestRunOutputModesAndPreflight(t *testing.T) {
	t.Parallel()

	t.Run("compile_only_writes_nothing", func(t *testing.T) {
		t.Parallel()
		root := writeDemoFixture(t)
		var stdout bytes.Buffer
		err := build.Run(t.Context(), logger.NewNop(), nil, build.Request{WorkDir: root}, &stdout)
		require.NoError(t, err)
		assert.Empty(t, stdout.Bytes())
	})

	t.Run("compile_only_surfaces_compile_errors", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeTestFile(t, root, "broken.proto", "syntax = \"proto3\";\npackage broken;\nmessage Broken { MissingType x = 1; }\n")
		err := build.Run(t.Context(), logger.NewNop(), nil, build.Request{WorkDir: root}, &bytes.Buffer{})
		require.ErrorContains(t, err, "MissingType")
	})

	t.Run("canceled_context", func(t *testing.T) {
		t.Parallel()
		root := writeDemoFixture(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		err := build.Run(ctx, logger.NewNop(), nil, build.Request{WorkDir: root}, &bytes.Buffer{})
		require.ErrorIs(t, err, context.Canceled)

		err = build.Run(ctx, logger.NewNop(), nil, build.Request{WorkDir: root, Output: "-"}, &bytes.Buffer{})
		require.ErrorIs(t, err, context.Canceled)
	})

	t.Run("format_or_compression_without_output_fails", func(t *testing.T) {
		t.Parallel()
		root := writeDemoFixture(t)
		err := build.Run(t.Context(), logger.NewNop(), nil, build.Request{WorkDir: root, Format: build.FormatJSON}, &bytes.Buffer{})
		require.ErrorContains(t, err, "require --output")

		err = build.Run(t.Context(), logger.NewNop(), nil, build.Request{WorkDir: root, Compression: build.CompressionGzip}, &bytes.Buffer{})
		require.ErrorContains(t, err, "require --output")
	})

	t.Run("stdout_writes_encoded_bytes", func(t *testing.T) {
		t.Parallel()
		root := writeDemoFixture(t)
		var stdout bytes.Buffer
		err := build.Run(t.Context(), logger.NewNop(), nil, build.Request{
			WorkDir: root,
			Output:  "-",
			Format:  build.FormatJSON,
		}, &stdout)
		require.NoError(t, err)
		assert.Contains(t, stdout.String(), `"demo/v1/demo.proto"`)
		assert.Equal(t, 1, bytes.Count(stdout.Bytes(), []byte("\n")))
	})

	t.Run("file_output_creates_parent_dirs_and_preserves_mode", func(t *testing.T) {
		t.Parallel()
		root := writeDemoFixture(t)
		outDir := t.TempDir()
		outFile := filepath.Join(outDir, "nested", "api.pb")

		err := build.Run(t.Context(), logger.NewNop(), nil, build.Request{
			WorkDir: root,
			Output:  outFile,
		}, &bytes.Buffer{})
		require.NoError(t, err)

		raw, err := os.ReadFile(outFile)
		require.NoError(t, err)
		var decoded descriptorpb.FileDescriptorSet
		require.NoError(t, proto.Unmarshal(raw, &decoded))
		assert.Equal(t, []string{"demo/v1/demo.proto"}, descriptorNames(&decoded))

		if runtime.GOOS != "windows" {
			require.NoError(t, os.Chmod(outFile, 0o600))
			err = build.Run(t.Context(), logger.NewNop(), nil, build.Request{
				WorkDir: root,
				Output:  outFile,
			}, &bytes.Buffer{})
			require.NoError(t, err)
			info, err := os.Stat(outFile)
			require.NoError(t, err)
			assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
		}
	})

	t.Run("binpb_fast_path_matches_build_and_encode", func(t *testing.T) {
		t.Parallel()

		modes := []struct {
			name              string
			excludeImports    bool
			excludeSourceInfo bool
			compression       build.Compression
		}{
			{name: "full_none", compression: build.CompressionNone},
			{name: "full_gzip", compression: build.CompressionGzip},
			{name: "exclude_imports_and_source_info", excludeImports: true, excludeSourceInfo: true, compression: build.CompressionNone},
		}

		for _, mode := range modes {
			t.Run(mode.name, func(t *testing.T) {
				t.Parallel()
				root := writeShopFixture(t)
				req := build.Request{
					WorkDir:           root,
					ExcludeImports:    mode.excludeImports,
					ExcludeSourceInfo: mode.excludeSourceInfo,
				}
				res, err := build.Build(t.Context(), logger.NewNop(), nil, req)
				require.NoError(t, err)
				wantRaw, err := build.Encode(t.Context(), res, build.FormatBinPB, mode.compression)
				require.NoError(t, err)

				var stdout bytes.Buffer
				runReq := req
				runReq.Output = "-"
				runReq.Format = build.FormatBinPB
				runReq.Compression = mode.compression
				require.NoError(t, build.Run(t.Context(), logger.NewNop(), nil, runReq, &stdout))

				gotRaw := stdout.Bytes()
				if mode.compression == build.CompressionGzip {
					gotRaw = mustGunzip(t, gotRaw)
					wantRaw = mustGunzip(t, wantRaw)
				}

				var gotSet, wantSet descriptorpb.FileDescriptorSet
				require.NoError(t, proto.Unmarshal(gotRaw, &gotSet))
				require.NoError(t, proto.Unmarshal(wantRaw, &wantSet))
				assert.Equal(t, descriptorNames(&wantSet), descriptorNames(&gotSet))
				assert.True(t, proto.Equal(&wantSet, &gotSet))
			})
		}
	})

	t.Run("preflight_rejects_directory_output", func(t *testing.T) {
		t.Parallel()
		root := writeDemoFixture(t)
		outDir := t.TempDir()
		err := build.Run(t.Context(), logger.NewNop(), nil, build.Request{
			WorkDir: root,
			Output:  outDir,
		}, &bytes.Buffer{})
		require.ErrorContains(t, err, "not a regular file")
	})

	t.Run("preflight_rejects_symlink_output_and_dangling_parent", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS == "windows" {
			t.Skip("symlink permissions vary on Windows")
		}
		root := writeDemoFixture(t)
		outDir := t.TempDir()
		target := filepath.Join(outDir, "real.pb")
		require.NoError(t, os.WriteFile(target, []byte("old"), 0o644))
		link := filepath.Join(outDir, "link.pb")
		require.NoError(t, os.Symlink(target, link))

		err := build.Run(t.Context(), logger.NewNop(), nil, build.Request{
			WorkDir: root,
			Output:  link,
		}, &bytes.Buffer{})
		require.ErrorContains(t, err, "not a regular file")

		danglingParent := filepath.Join(outDir, "dangling")
		require.NoError(t, os.Symlink(filepath.Join(outDir, "missing-target"), danglingParent))
		err = build.Run(t.Context(), logger.NewNop(), nil, build.Request{
			WorkDir: root,
			Output:  filepath.Join(danglingParent, "sub", "out.pb"),
		}, &bytes.Buffer{})
		require.Error(t, err)
	})
}

func mustGunzip(t *testing.T, compressed []byte) []byte {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(compressed))
	require.NoError(t, err)
	defer func() { assert.NoError(t, gz.Close()) }()
	plain, err := io.ReadAll(gz)
	require.NoError(t, err)
	return plain
}
