package build

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/easyp-tech/easyp/internal/logger"
)

func TestRunOutputModesAndPreflight(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTestFile(t, root, "protobuf.mod", "module github.com/acme/demo\nroots proto\n")
	writeTestFile(t, root, "proto/demo/v1/demo.proto", "syntax = \"proto3\";\npackage demo.v1;\nmessage Demo { string id = 1; }\n")

	t.Run("compile_only_writes_nothing", func(t *testing.T) {
		t.Parallel()
		var stdout bytes.Buffer
		err := Run(t.Context(), logger.NewNop(), nil, Request{WorkDir: root}, &stdout)
		require.NoError(t, err)
		assert.Empty(t, stdout.Bytes())
	})

	t.Run("format_or_compression_without_output_fails", func(t *testing.T) {
		t.Parallel()
		err := Run(t.Context(), logger.NewNop(), nil, Request{WorkDir: root, Format: FormatJSON}, &bytes.Buffer{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "require --output")

		err = Run(t.Context(), logger.NewNop(), nil, Request{WorkDir: root, Compression: CompressionGzip}, &bytes.Buffer{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "require --output")
	})

	t.Run("stdout_writes_encoded_bytes", func(t *testing.T) {
		t.Parallel()
		var stdout bytes.Buffer
		err := Run(t.Context(), logger.NewNop(), nil, Request{
			WorkDir: root,
			Output:  "-",
			Format:  FormatJSON,
		}, &stdout)
		require.NoError(t, err)
		assert.Contains(t, stdout.String(), `"demo/v1/demo.proto"`)
	})

	t.Run("file_output_creates_parent_dirs_and_preserves_mode", func(t *testing.T) {
		t.Parallel()
		outDir := t.TempDir()
		outFile := filepath.Join(outDir, "nested", "api.pb")

		err := Run(t.Context(), logger.NewNop(), nil, Request{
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
			err = Run(t.Context(), logger.NewNop(), nil, Request{
				WorkDir: root,
				Output:  outFile,
			}, &bytes.Buffer{})
			require.NoError(t, err)
			info, err := os.Stat(outFile)
			require.NoError(t, err)
			assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
		}
	})

	t.Run("preflight_rejects_directory_output", func(t *testing.T) {
		t.Parallel()
		outDir := t.TempDir()
		err := Run(t.Context(), logger.NewNop(), nil, Request{
			WorkDir: root,
			Output:  outDir,
		}, &bytes.Buffer{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not a regular file")
	})

	t.Run("preflight_rejects_symlink_output_and_dangling_parent", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS == "windows" {
			t.Skip("symlink permissions vary on Windows")
		}
		outDir := t.TempDir()
		target := filepath.Join(outDir, "real.pb")
		require.NoError(t, os.WriteFile(target, []byte("old"), 0o644))
		link := filepath.Join(outDir, "link.pb")
		require.NoError(t, os.Symlink(target, link))

		err := Run(t.Context(), logger.NewNop(), nil, Request{
			WorkDir: root,
			Output:  link,
		}, &bytes.Buffer{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not a regular file")

		danglingParent := filepath.Join(outDir, "dangling")
		require.NoError(t, os.Symlink(filepath.Join(outDir, "missing-target"), danglingParent))
		err = Run(t.Context(), logger.NewNop(), nil, Request{
			WorkDir: root,
			Output:  filepath.Join(danglingParent, "sub", "out.pb"),
		}, &bytes.Buffer{})
		require.Error(t, err)
	})
}
