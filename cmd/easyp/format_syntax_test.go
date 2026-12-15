package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/easyp-tech/easyp/internal/api"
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

// TestFormatRejectedFileLikeBuf checks files buf rejects: the same exit code,
// no output, no file written, and the position of the first error.
func TestFormatRejectedFileLikeBuf(t *testing.T) {
	cases := []formatModeCase{
		{
			name:  "stdout",
			files: map[string]string{"a/x.proto": "../broken/garbage_top_punct.proto", "a/ok.proto": "message.proto"},
			args:  []string{"a"},
		},
		{
			name:  "write leaves every file untouched",
			files: map[string]string{"a/x.proto": "../broken/typo_keyword_syntax.proto", "a/y.proto": "message.proto"},
			args:  []string{"-w", "a"},
		},
		{
			name:  "stdin",
			args:  []string{"--stdin-filepath", "dir/x.proto"},
			stdin: "syntax = \"proto3\";\n\n\tmessage {}\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := runBufFormatCase(t, tc)
			got := runEasypFormatCase(t, tc)
			assert.Equal(t, want.code, got.code, "exit code; easyp stderr: %s", got.stderr)
			assert.Equal(t, api.ExitCodeError, got.code)
			assert.Equal(t, want.stdout, got.stdout, "stdout")
			assert.Equal(t, want.tree, got.tree, "files after the run")
			assert.Equal(t, failurePosition(t, want.stderr), failurePosition(t, got.stderr))
		})
	}
}

// TestFormatFailsInsteadOfDroppingSource checks deviation 2: where buf drops
// code from a broken file and exits 0, EasyP fails with exit code 2 at the
// first token it would drop and leaves every file untouched.
func TestFormatFailsInsteadOfDroppingSource(t *testing.T) {
	tc := formatModeCase{
		files: map[string]string{"a/x.proto": "../broken/typo_keyword_top.proto", "a/y.proto": "message.proto"},
		args:  []string{"-w", "a"},
	}
	content, err := os.ReadFile(filepath.Join(formatCorpus, "..", "broken", "typo_keyword_top.proto"))
	require.NoError(t, err)
	root := layoutFormatCase(t, tc)
	before := snapshotTree(t, root)
	bufGot := runBufFormatCase(t, tc)

	got := runEasypFormatCase(t, tc)

	assert.Equal(t, api.ExitCodeError, got.code)
	assert.Empty(t, got.stdout)
	assert.Equal(t, before, got.tree)
	// typo_keyword_top.proto: `mesage Bad {` on line 5, its body's
	// `int32` on line 6 is the first token buf would drop.
	assert.Equal(t, "Failure: "+filepath.FromSlash("a/x.proto")+":6:3:", failurePosition(t, got.stderr))

	require.Equal(t, api.ExitCodeOK, bufGot.code, "buf formats this file, dropping code")
	assert.NotEqual(t, string(content), bufGot.tree["a/x.proto"], "buf rewrites the file")
}
