package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/easyp-tech/easyp/internal/api"
	"github.com/easyp-tech/easyp/internal/format/reference"
)

const formatCorpus = "../../internal/format/testdata/compat/simple"

// brokenProto is a file buf rejects (a message without a name), so
// formatting a skipped directory that contains it would fail the command.
const brokenProto = "message {\n"

// writeFormatWorkspace lays out corpus inputs so that the output order
// exercises buf's path ordering (`a-b/` < `a.` < `a/` < `a_`).
func writeFormatWorkspace(t *testing.T, dir string) {
	t.Helper()
	files := map[string]string{
		"a.proto":            "message.proto",
		"a/b.proto":          "service.proto",
		"a-b/c.proto":        "enum.proto",
		"a_b.proto":          "whitespace.proto",
		"Z.proto":            "blank.proto",
		"deep/x/y/z.proto":   "empty.proto",
		"deep/x/y/zz.proto":  "message.proto",
		"deep/not-proto.txt": "message.proto",
		// Hidden files are formatted, like buf; only hidden directories
		// are skipped without a path (deviation 1).
		".hidden.proto":   "enum.proto",
		"deep/.dot.proto": "service.proto",
	}
	for rel, name := range files {
		content, err := os.ReadFile(filepath.Join(formatCorpus, name))
		require.NoError(t, err)
		writeCLITestFile(t, dir, rel, string(content))
	}
}

func writeSkippedDirectories(t *testing.T, dir string) {
	t.Helper()
	writeCLITestFile(t, dir, "easyp_vendor/dep/v.proto", brokenProto)
	writeCLITestFile(t, dir, "node_modules/pkg/n.proto", brokenProto)
	writeCLITestFile(t, dir, ".hidden/h.proto", brokenProto)
	writeCLITestFile(t, dir, "a/.cache/c.proto", brokenProto)
	writeCLITestFile(t, dir, "nested/x.proto", brokenProto)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "nested", ".git"), 0o700))
}

func runFormat(t *testing.T, dir string, args ...string) (int, string, string) {
	t.Helper()
	t.Chdir(dir)
	var stdout, stderr bytes.Buffer
	code := runCLIWithWriters(t.Context(), append([]string{"easyp", "format"}, args...), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func runBufFormat(t *testing.T, dir string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), reference.Buf(t), "format")
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	require.NoError(t, err, stderr.String())
	return string(out)
}

// Cases use t.Chdir and therefore stay sequential.
func TestFormatWithoutPathMatchesBufAndSkipsVendorHiddenAndNestedRepos(t *testing.T) {
	clean := t.TempDir()
	writeFormatWorkspace(t, clean)
	want := runBufFormat(t, clean)

	dir := t.TempDir()
	writeFormatWorkspace(t, dir)
	writeSkippedDirectories(t, dir)

	code, stdout, stderr := runFormat(t, dir)

	assert.Equal(t, api.ExitCodeOK, code, stderr)
	assert.Empty(t, stderr)
	assert.Equal(t, want, stdout)
}

func TestFormatExplicitPathMatchesBuf(t *testing.T) {
	dir := t.TempDir()
	writeFormatWorkspace(t, dir)
	want := runBufFormat(t, dir)

	code, stdout, stderr := runFormat(t, filepath.Dir(dir), filepath.Base(dir))

	assert.Equal(t, api.ExitCodeOK, code, stderr)
	assert.Equal(t, want, stdout)
}

func TestFormatWithoutPathSkipsVendorHiddenAndNestedRepos(t *testing.T) {
	dir := t.TempDir()
	input, err := os.ReadFile(filepath.Join(formatCorpus, "message.proto"))
	require.NoError(t, err)
	want, err := os.ReadFile(filepath.Join(formatCorpus, "message.golden"))
	require.NoError(t, err)
	writeCLITestFile(t, dir, "api/message.proto", string(input))
	writeSkippedDirectories(t, dir)

	code, stdout, stderr := runFormat(t, dir)

	assert.Equal(t, api.ExitCodeOK, code, stderr)
	assert.Equal(t, string(want), stdout)
}

func TestFormatExplicitFile(t *testing.T) {
	dir := t.TempDir()
	input, err := os.ReadFile(filepath.Join(formatCorpus, "service.proto"))
	require.NoError(t, err)
	want, err := os.ReadFile(filepath.Join(formatCorpus, "service.golden"))
	require.NoError(t, err)
	writeCLITestFile(t, dir, "easyp_vendor/service.proto", string(input))

	code, stdout, stderr := runFormat(t, dir, filepath.Join("easyp_vendor", "service.proto"))

	assert.Equal(t, api.ExitCodeOK, code, stderr)
	assert.Equal(t, string(want), stdout)
}

func TestFormatPrintsNothingWhenAnyFileFails(t *testing.T) {
	dir := t.TempDir()
	input, err := os.ReadFile(filepath.Join(formatCorpus, "message.proto"))
	require.NoError(t, err)
	writeCLITestFile(t, dir, "a.proto", string(input))
	writeCLITestFile(t, dir, "b.proto", brokenProto)

	code, stdout, stderr := runFormat(t, dir)

	assert.Equal(t, api.ExitCodeError, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, "b.proto")
}
