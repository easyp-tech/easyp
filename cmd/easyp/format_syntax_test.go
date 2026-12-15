package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/easyp-tech/easyp/internal/api"
	"github.com/easyp-tech/easyp/internal/format/reference"
)

// failurePosition returns the "Failure: <path>:<line>:<column>:" prefix of
// the first stderr line: buf and EasyP report the same position of the first
// error, with their own messages (deviation 3).
func failurePosition(t *testing.T, stderr string) string {
	t.Helper()
	first, _, _ := strings.Cut(stderr, "\n")
	require.True(t, strings.HasPrefix(first, "Failure: "), "stderr: %q", stderr)
	parts := strings.SplitN(first, ":", 5)
	require.Len(t, parts, 5, "stderr: %q", stderr)
	return strings.Join(parts[:4], ":") + ":"
}

// layoutSyntaxCase writes files, mapping their paths to corpus inputs
// relative to formatCorpus, into a new directory and returns it.
func layoutSyntaxCase(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, name := range files {
		content, err := os.ReadFile(filepath.Join(formatCorpus, filepath.FromSlash(name)))
		require.NoError(t, err)
		writeCLITestFile(t, dir, rel, string(content))
	}
	return dir
}

// runBufFormatIn runs the pinned buf format with args in dir and returns its
// exit code, stdout and stderr.
func runBufFormatIn(t *testing.T, dir string, args ...string) (int, string, string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), reference.Buf(t), append([]string{"format"}, args...)...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else {
		require.NoError(t, err, stderr.String())
	}
	return code, stdout.String(), stderr.String()
}

// TestFormatRejectedFileLikeBuf checks files buf rejects: no output, buf's
// exit code 1 mapped to 2 (deviation 4), and the position of the first error.
func TestFormatRejectedFileLikeBuf(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
	}{
		{
			name:  "garbage at top level",
			files: map[string]string{"a/x.proto": "../broken/garbage_top_punct.proto", "a/ok.proto": "message.proto"},
		},
		{
			name:  "misspelled syntax keyword",
			files: map[string]string{"a/x.proto": "../broken/typo_keyword_syntax.proto", "a/y.proto": "message.proto"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := layoutSyntaxCase(t, tc.files)
			bufCode, bufStdout, bufStderr := runBufFormatIn(t, dir, "a")

			code, stdout, stderr := runFormat(t, dir, "a")

			assert.Equal(t, 1, bufCode, "buf rejects this input")
			assert.Equal(t, api.ExitCodeError, code)
			assert.Equal(t, bufStdout, stdout, "stdout")
			assert.Equal(t, failurePosition(t, bufStderr), failurePosition(t, stderr))
		})
	}
}

// TestFormatFailsInsteadOfDroppingSource checks deviation 2: where buf drops
// code from a broken file and exits 0, EasyP fails with exit code 2 at the
// first token it would drop and prints nothing.
func TestFormatFailsInsteadOfDroppingSource(t *testing.T) {
	dir := layoutSyntaxCase(t, map[string]string{"a/x.proto": "../broken/typo_keyword_top.proto", "a/y.proto": "message.proto"})
	bufCode, _, bufStderr := runBufFormatIn(t, dir, "a")

	code, stdout, stderr := runFormat(t, dir, "a")

	assert.Equal(t, api.ExitCodeError, code)
	assert.Empty(t, stdout)
	// typo_keyword_top.proto: `mesage Bad {` on line 5, its body's
	// `int32` on line 6 is the first token buf would drop.
	assert.Equal(t, "Failure: "+filepath.FromSlash("a/x.proto")+":6:3:", failurePosition(t, stderr))

	require.Equal(t, 0, bufCode, "buf formats this file, dropping code: %s", bufStderr)
}
