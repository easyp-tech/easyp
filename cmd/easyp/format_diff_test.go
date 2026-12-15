package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/easyp-tech/easyp/internal/api"
)

// diffFiles adds inputs whose diffs exercise the system diff: a file without
// a final newline, one that formats to nothing, a CRLF file and one that GNU
// and Apple diff align differently.
var diffFiles = map[string]string{
	"a/x.proto":         "message.proto",
	"a/ok.proto":        "service.golden",
	"sub/c.proto":       "enum.proto",
	"sub/nonl.proto":    "whitespace.proto",
	"sub/blank.proto":   "blank.proto",
	"sub/crlf.proto":    "../comments/crlf.proto",
	"sub/aligned.proto": "../comments/block.proto",
}

// Cases use t.Chdir and therefore stay sequential.
func TestFormatDiffMatchesBuf(t *testing.T) {
	cases := []formatModeCase{
		{name: "diff unformatted file", files: modeFiles, args: []string{"-d", "a/x.proto"}},
		{name: "diff long flag", files: modeFiles, args: []string{"--diff", "a/x.proto"}},
		{name: "diff cwd", files: diffFiles, args: []string{"-d"}},
		{name: "diff dir", files: diffFiles, args: []string{"-d", "sub"}},
		{name: "diff dir from subdir", files: diffFiles, args: []string{"-d", "../sub"}, cwd: "a"},
		{name: "diff absolute dir", files: diffFiles, args: []string{"-d", rootPlaceholder + "/sub"}},
		{name: "diff with path", files: diffFiles, args: []string{"-d", "--path", "sub/crlf.proto"}},
		{name: "diff formatted", files: map[string]string{"ok.proto": "service.golden"}, args: []string{"-d"}},
		{name: "diff formatted exit code", files: map[string]string{"ok.proto": "service.golden"}, args: []string{"-d", "--exit-code"}},
		{name: "diff exit code", files: diffFiles, args: []string{"-d", "--exit-code"}},
		{name: "diff write", files: diffFiles, args: []string{"-d", "-w"}},
		{name: "diff write exit code", files: diffFiles, args: []string{"-w", "--exit-code", "-d"}},
		{name: "diff write output conflict", files: diffFiles, args: []string{"-d", "-w", "-o", "out"}},
		{name: "diff output stdout", files: diffFiles, args: []string{"-d", "-o", "-"}},
		{name: "diff output proto file", files: diffFiles, args: []string{"-d", "-o", "out.proto", "a"}},
		{name: "diff output dir exit code", files: diffFiles, args: []string{"-d", "-o", "out", "--exit-code", "sub"}},

		{name: "diff without diff program", files: diffFiles, noDiffProgram: true, args: []string{"-d"}},
		{name: "diff formatted without diff program", files: map[string]string{"ok.proto": "service.golden"}, noDiffProgram: true, args: []string{"-d"}},
		{name: "diff stdin without diff program", stdin: unformattedProto, noDiffProgram: true, args: []string{"-d", "--stdin-filepath", "bar.proto"}},

		{name: "diff stdin", stdin: unformattedProto, args: []string{"-d", "--stdin-filepath", "foo/bar.proto"}},
		{name: "diff stdin formatted", stdin: formattedProto, args: []string{"-d", "--stdin-filepath", "bar.proto"}},
		{name: "diff stdin exit code", stdin: unformattedProto, args: []string{"-d", "--exit-code", "--stdin-filepath", "bar.proto"}},
		{name: "diff stdin with write", stdin: unformattedProto, args: []string{"-d", "-w", "--stdin-filepath", "bar.proto"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertFormatLikeBuf(t, tc)
		})
	}
}

// TestFormatDiffHeaderUsesSlashes runs on every OS, Windows included, where
// the paths of nested files are joined with backslashes: like buf, the -d
// header names them with forward slashes.
func TestFormatDiffHeaderUsesSlashes(t *testing.T) {
	if _, err := exec.LookPath("diff"); err != nil {
		t.Skip("no diff program in PATH")
	}
	cases := []struct {
		name string
		args []string
	}{
		{name: "current directory", args: []string{"-d"}},
		{name: "directory", args: []string{"-d", "a"}},
		{name: "file", args: []string{"-d", "a/b/x.proto"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeCLITestFile(t, dir, "a/b/x.proto", unformattedProto)

			code, stdout, stderr := runFormat(t, dir, tc.args...)

			require.Equal(t, api.ExitCodeOK, code, stderr)
			lines := strings.SplitN(stdout, "\n", 4)
			require.Len(t, lines, 4, stdout)
			assert.Equal(t, "diff -u a/b/x.proto.orig a/b/x.proto", lines[0])
			assert.True(t, strings.HasPrefix(lines[1], "--- a/b/x.proto.orig\t"), lines[1])
			assert.True(t, strings.HasPrefix(lines[2], "+++ a/b/x.proto\t"), lines[2])
		})
	}
}

// Unlike buf, which runs the system diff in every mode, EasyP needs it only
// for -d: without it buf fails to print or write unformatted files.
func TestFormatWithoutDiffProgram(t *testing.T) {
	cases := []struct {
		args       []string
		wantCode   int
		wantStdout string
		wantFile   string
	}{
		{args: nil, wantCode: api.ExitCodeOK, wantStdout: formattedProto, wantFile: unformattedProto},
		{args: []string{"-w"}, wantCode: api.ExitCodeOK, wantFile: formattedProto},
		{args: []string{"--exit-code"}, wantCode: api.ExitCodeFindings, wantStdout: formattedProto, wantFile: unformattedProto},
	}
	for _, tc := range cases {
		t.Run(strings.Join(append([]string{"format"}, tc.args...), " "), func(t *testing.T) {
			dir := t.TempDir()
			writeCLITestFile(t, dir, "a.proto", unformattedProto)
			t.Setenv("PATH", t.TempDir())

			code, stdout, stderr := runFormat(t, dir, tc.args...)

			assert.Equal(t, tc.wantCode, code, stderr)
			assert.Equal(t, tc.wantStdout, stdout)
			assert.Empty(t, stderr)
			content, err := os.ReadFile(filepath.Join(dir, "a.proto"))
			require.NoError(t, err)
			assert.Equal(t, tc.wantFile, string(content))
		})
	}
}
