package main

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/easyp-tech/easyp/internal/api"
	"github.com/easyp-tech/easyp/internal/format/reference"
)

// rootPlaceholder in a case argument is replaced with the temporary root the
// command runs in; in outputs the root is replaced back before comparison.
const rootPlaceholder = "$ROOT"

// formatModeCase lays out one workspace and runs both the pinned buf and
// easyp in identical copies of it.
type formatModeCase struct {
	name string
	// files maps slash-separated paths to corpus file names under formatCorpus.
	files map[string]string
	// links maps slash-separated paths to symlink targets.
	links map[string]string
	dirs  []string
	// cwd is the slash-separated directory, relative to the root, both
	// commands run in.
	cwd   string
	args  []string
	stdin string
	// noDiffProgram runs both commands with PATH set to an empty directory,
	// so that no system diff is found.
	noDiffProgram bool
}

type formatModeResult struct {
	code   int
	stdout string
	stderr string
	tree   map[string]string
}

// bufExitCode maps buf's exit codes to EasyP's contract (deviation 4).
func bufExitCode(code int) int {
	switch code {
	case 0:
		return api.ExitCodeOK
	case 100:
		return api.ExitCodeFindings
	default:
		return api.ExitCodeError
	}
}

func layoutFormatCase(t *testing.T, tc formatModeCase) string {
	t.Helper()
	root := t.TempDir()
	// t.TempDir is under a symlinked directory on macOS; resolve it so that
	// paths printed by either tool are comparable.
	root, err := filepath.EvalSymlinks(root)
	require.NoError(t, err)
	for rel, name := range tc.files {
		content, err := os.ReadFile(filepath.Join(formatCorpus, name))
		require.NoError(t, err)
		writeCLITestFile(t, root, rel, string(content))
	}
	for _, dir := range tc.dirs {
		require.NoError(t, os.MkdirAll(filepath.Join(root, filepath.FromSlash(dir)), 0o755))
	}
	for rel, target := range tc.links {
		link := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(link), 0o755))
		require.NoError(t, os.Symlink(filepath.FromSlash(target), link))
	}
	return root
}

func caseArgs(tc formatModeCase, root string) []string {
	args := make([]string, len(tc.args))
	for i, arg := range tc.args {
		args[i] = strings.ReplaceAll(arg, rootPlaceholder, root)
	}
	return args
}

// snapshotTree records every regular file and symlink under root.
func snapshotTree(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		switch {
		case entry.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			tree[rel] = "-> " + filepath.ToSlash(target)
		case entry.IsDir():
			if rel != "." {
				tree[rel+"/"] = ""
			}
		default:
			content, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			tree[rel] = string(content)
		}
		return nil
	})
	require.NoError(t, err)
	return tree
}

// normalizeRoot replaces root as given and with forward slashes, the
// spelling diff headers use on Windows.
func normalizeRoot(s, root string) string {
	s = strings.ReplaceAll(s, root, rootPlaceholder)
	return strings.ReplaceAll(s, strings.ReplaceAll(root, `\`, "/"), rootPlaceholder)
}

// diffTimestamp matches the timestamp the system diff prints after the file
// name in "--- " and "+++ " header lines; Apple and GNU diff format it
// differently and it is the temporary file's modification time.
var diffTimestamp = regexp.MustCompile(`(?m)^((?:---|\+\+\+) [^\t\n]*)\t[^\n]*$`)

// normalizeStdout replaces the root and diff header timestamps.
func normalizeStdout(s, root string) string {
	return diffTimestamp.ReplaceAllString(normalizeRoot(s, root), "$1\t<timestamp>")
}

func runBufFormatCase(t *testing.T, tc formatModeCase) formatModeResult {
	t.Helper()
	root := layoutFormatCase(t, tc)
	cmd := exec.CommandContext(t.Context(), reference.Buf(t), append([]string{"format"}, caseArgs(tc, root)...)...)
	cmd.Dir = filepath.Join(root, filepath.FromSlash(tc.cwd))
	cmd.Stdin = strings.NewReader(tc.stdin)
	if tc.noDiffProgram {
		cmd.Env = append(os.Environ(), "PATH="+t.TempDir())
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	code := 0
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		require.ErrorAs(t, err, &exitErr, stderr.String())
		code = exitErr.ExitCode()
	}
	return formatModeResult{
		code:   bufExitCode(code),
		stdout: normalizeStdout(stdout.String(), root),
		stderr: normalizeRoot(bufFailure(stderr.String()), root),
		tree:   snapshotTree(t, root),
	}
}

// bufFailure drops the usage text buf prints before an invalid-argument
// failure; EasyP prints only the failure.
func bufFailure(stderr string) string {
	if i := strings.Index(stderr, "Failure: "); i > 0 {
		return stderr[i:]
	}
	return stderr
}

func runEasypFormatCase(t *testing.T, tc formatModeCase) formatModeResult {
	t.Helper()
	root := layoutFormatCase(t, tc)
	t.Chdir(filepath.Join(root, filepath.FromSlash(tc.cwd)))
	if tc.noDiffProgram {
		t.Setenv("PATH", t.TempDir())
	}
	var stdout, stderr bytes.Buffer
	args := append([]string{"easyp", "format"}, caseArgs(tc, root)...)
	code := runCLIWithIO(t.Context(), args, strings.NewReader(tc.stdin), &stdout, &stderr)
	return formatModeResult{
		code:   code,
		stdout: normalizeStdout(stdout.String(), root),
		stderr: normalizeRoot(stderr.String(), root),
		tree:   snapshotTree(t, root),
	}
}

func assertFormatLikeBuf(t *testing.T, tc formatModeCase) {
	t.Helper()
	if len(tc.links) > 0 && runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	want := runBufFormatCase(t, tc)
	got := runEasypFormatCase(t, tc)
	assert.Equal(t, want.code, got.code, "exit code; easyp stderr: %s", got.stderr)
	assert.Equal(t, want.stdout, got.stdout, "stdout")
	if want.code == api.ExitCodeError && !tc.noDiffProgram {
		assertUsageFailure(t, want.stderr, got.stderr)
	} else {
		assert.Equal(t, want.stderr, got.stderr, "stderr")
	}
	assert.Equal(t, want.tree, got.tree, "files after the run")
}

// assertUsageFailure compares the stderr of a usage error, which is outside
// the output contract: EasyP prints one "Failure: <message>" line in its own
// wording, so only the prefix is compared with buf's.
func assertUsageFailure(t *testing.T, bufStderr, easypStderr string) {
	t.Helper()
	const prefix = "Failure: "
	assert.True(t, strings.HasPrefix(bufStderr, prefix), "buf stderr: %s", bufStderr)
	assert.True(t, strings.HasPrefix(easypStderr, prefix), "easyp stderr: %s", easypStderr)
	assert.Equal(t, 1, strings.Count(easypStderr, "\n"), "easyp prints one failure line: %s", easypStderr)
}

// workspace with an unformatted file, an already formatted one and a
// subdirectory, used by most mode cases.
var modeFiles = map[string]string{
	"a/x.proto":   "message.proto",
	"a/ok.proto":  "service.golden",
	"sub/c.proto": "enum.proto",
}

const (
	unformattedProto = "syntax=\"proto3\";\nmessage A{int32 a=1;}\n"
	formattedProto   = "syntax = \"proto3\";\n\nmessage A {\n  int32 a = 1;\n}\n"
)

// On Windows both tools print the root with backslashes in messages and with
// forward slashes in diff headers.
func TestNormalizeRootReplacesBothSpellings(t *testing.T) {
	t.Parallel()
	const root = `C:\Users\me\Temp\001`
	out := "--- C:/Users/me/Temp/001/a/x.proto.orig\n+++ C:/Users/me/Temp/001/a/x.proto\nFailure: C:\\Users\\me\\Temp\\001\\a: not found\n"

	got := normalizeRoot(out, root)

	assert.Equal(t, "--- $ROOT/a/x.proto.orig\n+++ $ROOT/a/x.proto\nFailure: $ROOT\\a: not found\n", got)
}

// Cases use t.Chdir and therefore stay sequential.
func TestFormatModesMatchBuf(t *testing.T) {
	cases := []formatModeCase{
		{name: "write rewrites changed files", files: modeFiles, args: []string{"-w"}},
		{name: "write explicit file", files: modeFiles, args: []string{"-w", "a/x.proto"}},
		{name: "write explicit dir", files: modeFiles, args: []string{"-w", "a"}},
		{name: "write with exit code", files: modeFiles, args: []string{"-w", "--exit-code"}},
		{name: "write formatted with exit code", files: map[string]string{"ok.proto": "service.golden"}, args: []string{"-w", "--exit-code"}},
		{name: "exit code unformatted", files: modeFiles, args: []string{"--exit-code"}},
		{name: "exit code formatted", files: map[string]string{"a/ok.proto": "service.golden"}, args: []string{"--exit-code"}},
		{name: "write with output", files: modeFiles, args: []string{"-w", "-o", "out"}},
		{name: "output before write", files: modeFiles, args: []string{"-o", "out.proto", "-w"}},
		{name: "write with output stdout", files: modeFiles, args: []string{"-w", "-o", "-"}},
		{name: "output stdout", files: modeFiles, args: []string{"-o", "-"}},
		{name: "output proto file", files: modeFiles, args: []string{"-o", "../out.proto"}, cwd: "a", dirs: []string{"a"}},
		{name: "output proto file from file", files: modeFiles, args: []string{"-o", "out.proto", "a/x.proto"}},
		{name: "output new dir", files: modeFiles, args: []string{"-o", "../out"}, cwd: "a"},
		{name: "output absolute dir", files: modeFiles, args: []string{"-o", rootPlaceholder + "/out/nested", "a"}},
		{name: "output dir from file", files: modeFiles, args: []string{"-o", "out", "a/x.proto"}},
		{name: "output dir with path", files: modeFiles, args: []string{"-o", "out", "--path", "a/x.proto"}},
		{name: "output existing dir", files: modeFiles, dirs: []string{"out/a"}, args: []string{"-o", "out", "a"}},
		{name: "output non proto name is a dir", files: modeFiles, args: []string{"-o", "out.txt", "a"}},
		{name: "output existing non proto file", files: map[string]string{"a/x.proto": "message.proto", "f.txt": "blank.proto"}, args: []string{"-o", "f.txt", "a"}},
		{name: "output with exit code", files: modeFiles, args: []string{"--exit-code", "-o", "out.proto", "a"}},
		{name: "missing proto file", files: modeFiles, args: []string{"a/missing.proto"}},
		{name: "missing dir", files: modeFiles, args: []string{"missing"}},
		{name: "empty dir", files: modeFiles, dirs: []string{"empty"}, args: []string{"empty"}},
		{name: "empty cwd", dirs: []string{"empty"}, cwd: "empty"},
		{name: "empty absolute dir", files: modeFiles, dirs: []string{"empty"}, args: []string{rootPlaceholder + "/empty"}},

		{name: "stdin", stdin: unformattedProto, args: []string{"--stdin-filepath", "foo/bar.proto"}},
		{name: "stdin empty", args: []string{"--stdin-filepath", "foo/bar.proto"}},
		{name: "stdin exit code", stdin: unformattedProto, args: []string{"--stdin-filepath", "foo/bar.proto", "--exit-code"}},
		{name: "stdin formatted exit code", stdin: formattedProto, args: []string{"--stdin-filepath", "bar.proto", "--exit-code"}},
		{name: "stdin path is not read", files: modeFiles, stdin: formattedProto, args: []string{"--stdin-filepath", "a/x.proto"}},
		{name: "stdin not proto", stdin: unformattedProto, args: []string{"--stdin-filepath", "foo/bar.txt"}},
		{name: "stdin with input", files: modeFiles, stdin: unformattedProto, args: []string{"--stdin-filepath", "x.proto", "a"}},
		{name: "stdin with write", stdin: unformattedProto, args: []string{"-w", "--stdin-filepath", "x.proto"}},
		{name: "stdin with write and output", stdin: unformattedProto, args: []string{"-w", "-o", "o", "--stdin-filepath", "x.proto"}},
		{name: "stdin with output", stdin: unformattedProto, args: []string{"-o", "o.proto", "--stdin-filepath", "x.proto"}},
		{name: "stdin with path", stdin: unformattedProto, args: []string{"--path", "a", "--stdin-filepath", "x.proto"}},
		{name: "stdin with exclude path", stdin: unformattedProto, args: []string{"--exclude-path", "a", "--stdin-filepath", "x.proto"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertFormatLikeBuf(t, tc)
		})
	}
}
