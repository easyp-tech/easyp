package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/easyp-tech/easyp/internal/api"
)

func TestFormatWriteKeepsUnchangedFilesUntouched(t *testing.T) {
	dir := layoutFormatCase(t, formatModeCase{files: modeFiles})
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	for rel := range modeFiles {
		require.NoError(t, os.Chtimes(filepath.Join(dir, filepath.FromSlash(rel)), old, old))
	}

	code, stdout, stderr := runFormat(t, dir, "-w")

	require.Equal(t, api.ExitCodeOK, code, stderr)
	assert.Empty(t, stdout)
	stat := func(rel string) os.FileInfo {
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel)))
		require.NoError(t, err)
		return info
	}
	assert.True(t, stat("a/ok.proto").ModTime().Equal(old), "already formatted file was rewritten")
	assert.False(t, stat("a/x.proto").ModTime().Equal(old), "unformatted file was not rewritten")
}

// buildFormatBinary compiles ./cmd/easyp into a temporary directory removed
// when t ends.
func buildFormatBinary(t *testing.T) string {
	t.Helper()
	binPath := filepath.Join(t.TempDir(), "easyp")
	if runtime.GOOS == "windows" {
		binPath += ".exe"
	}
	build := exec.CommandContext(t.Context(), "go", "build", "-o", binPath, ".")
	out, err := build.CombinedOutput()
	require.NoError(t, err, "go build: %s", out)
	return binPath
}

// TestFormatBinaryExitCodes checks the exit codes of deviation 4 through the
// real process exit, where buf returns 100 and 1.
func TestFormatBinaryExitCodes(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the easyp binary")
	}
	t.Parallel()
	binPath := buildFormatBinary(t)

	cases := []struct {
		name       string
		args       []string
		stdin      string
		wantCode   int
		wantStderr string
	}{
		{name: "formatted", args: []string{"--exit-code", "a/ok.proto"}, wantCode: api.ExitCodeOK},
		{name: "unformatted without exit code", args: []string{"a"}, wantCode: api.ExitCodeOK},
		{name: "unformatted with exit code", args: []string{"--exit-code", "a"}, wantCode: api.ExitCodeFindings},
		{name: "write with exit code", args: []string{"-w", "--exit-code", "sub"}, wantCode: api.ExitCodeFindings},
		{name: "stdin with exit code", args: []string{"--exit-code", "--stdin-filepath", "x.proto"}, stdin: unformattedProto, wantCode: api.ExitCodeFindings},
		{name: "write with output", args: []string{"-w", "-o", "out"}, wantCode: api.ExitCodeError, wantStderr: "Failure: cannot use --output when using --write\n"},
		{name: "parse error", args: []string{"broken"}, wantCode: api.ExitCodeError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := layoutFormatCase(t, formatModeCase{files: modeFiles})
			writeCLITestFile(t, dir, "broken/b.proto", brokenProto)
			cmd := exec.CommandContext(t.Context(), binPath, append([]string{"format"}, tc.args...)...)
			cmd.Dir = dir
			cmd.Stdin = strings.NewReader(tc.stdin)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			err := cmd.Run()
			code := 0
			if err != nil {
				var exitErr *exec.ExitError
				require.ErrorAs(t, err, &exitErr)
				code = exitErr.ExitCode()
			}
			assert.Equal(t, tc.wantCode, code, stderr.String())
			if tc.wantStderr != "" {
				assert.Equal(t, tc.wantStderr, stderr.String())
			}
		})
	}
}

// TestFormatInterruptedExits130 cancels the command context like SIGINT:
// formatting stops, nothing is written and the exit code is 130, also for
// -d, whose interrupted diff is no failure.
func TestFormatInterruptedExits130(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		{name: "write", args: []string{"-w"}},
		{name: "diff", args: []string{"-d"}},
		{name: "diff and write", args: []string{"-d", "-w"}},
		{name: "exit code", args: []string{"--exit-code"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeCLITestFile(t, dir, "a.proto", unformattedProto)
			t.Chdir(dir)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			var stdout, stderr bytes.Buffer

			code := runCLIWithWriters(ctx, append([]string{"easyp", "format"}, tc.args...), &stdout, &stderr)

			assert.Equal(t, api.ExitCodeInterrupted, code)
			assert.Empty(t, stdout.String())
			assert.NotContains(t, stderr.String(), "Failure")
			content, err := os.ReadFile(filepath.Join(dir, "a.proto"))
			require.NoError(t, err)
			assert.Equal(t, unformattedProto, string(content))
		})
	}
}

// cancelAtEOF is a stdin that cancels the command context when it is read
// to the end, as if SIGINT arrived just as the pipe closed.
type cancelAtEOF struct {
	r      io.Reader
	cancel context.CancelFunc
}

func (c cancelAtEOF) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if errors.Is(err, io.EOF) {
		c.cancel()
	}
	return n, err
}

// SIGINT interrupts --stdin-filepath while it waits on stdin, and output is
// not written once the command is interrupted.
func TestFormatStdinInterruptedExits130(t *testing.T) {
	args := []string{"easyp", "format", "--stdin-filepath", "f.proto"}

	t.Run("while waiting on stdin", func(t *testing.T) {
		stdin, stdinWriter := io.Pipe()
		t.Cleanup(func() {
			_ = stdinWriter.Close()
		})
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(50*time.Millisecond, cancel)
		var stdout, stderr bytes.Buffer
		done := make(chan int, 1)

		go func() {
			done <- runCLIWithIO(ctx, args, stdin, &stdout, &stderr)
		}()

		select {
		case code := <-done:
			assert.Equal(t, api.ExitCodeInterrupted, code, stderr.String())
			assert.Empty(t, stdout.String())
		case <-time.After(5 * time.Second):
			require.Fail(t, "format kept waiting on stdin after the interrupt")
		}
	})

	t.Run("after stdin is read", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		stdin := cancelAtEOF{r: strings.NewReader(unformattedProto), cancel: cancel}
		var stdout, stderr bytes.Buffer

		code := runCLIWithIO(ctx, args, stdin, &stdout, &stderr)

		assert.Equal(t, api.ExitCodeInterrupted, code, stderr.String())
		assert.Empty(t, stdout.String())
	})
}

// An interrupt while broken stdin is parsed wins over the parse failure. The
// interrupt is seen by Err once stdin is read, while Done stays open, so it
// arrives after reading and before the parse error is returned.
func TestFormatStdinInterruptedBeforeParseFailureExits130(t *testing.T) {
	var atEOF atomic.Bool
	ctx := cancelOnce{Context: t.Context(), done: atEOF.Load}
	stdin := io.MultiReader(strings.NewReader(brokenProto), eofHook{onEOF: func() { atEOF.Store(true) }})
	var stdout, stderr bytes.Buffer

	code := runCLIWithIO(ctx, []string{"easyp", "format", "--stdin-filepath", "f.proto"}, stdin, &stdout, &stderr)

	assert.Equal(t, api.ExitCodeInterrupted, code, stderr.String())
	assert.Empty(t, stdout.String())
	assert.NotContains(t, stderr.String(), "Failure")
}

// cancelOnce is a context interrupted, as by SIGINT, once done reports true:
// the interrupt arrives at a point the test observes on disk.
type cancelOnce struct {
	context.Context
	done func() bool
}

func (c cancelOnce) Err() error {
	if c.done() {
		return context.Canceled
	}
	return c.Context.Err()
}

// eofHook is an empty reader that calls onEOF when it is read.
type eofHook struct {
	onEOF func()
}

func (e eofHook) Read([]byte) (int, error) {
	e.onEOF()
	return 0, io.EOF
}

// An interrupt after the first file is written stops further writes and exits
// 130; files already written stay.
func TestFormatInterruptedWhileWritingStopsAndExits130(t *testing.T) {
	const count = 50
	cases := []struct {
		name string
		args []string
		// written is the path of the n-th result relative to the workspace.
		written func(n int) string
	}{
		{name: "output directory", args: []string{"-o", "out"}, written: func(n int) string { return fmt.Sprintf("out/f%02d.proto", n) }},
		{name: "write", args: []string{"-w"}, written: func(n int) string { return fmt.Sprintf("f%02d.proto", n) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for i := range count {
				writeCLITestFile(t, dir, fmt.Sprintf("f%02d.proto", i), unformattedProto)
			}
			isFormatted := func(n int) bool {
				content, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(tc.written(n))))
				return err == nil && string(content) == formattedProto
			}
			ctx := cancelOnce{Context: t.Context(), done: func() bool { return isFormatted(0) }}

			code, stdout, stderr := runFormatContext(t, ctx, dir, tc.args...)

			assert.Equal(t, api.ExitCodeInterrupted, code, stderr)
			assert.Empty(t, stdout)
			assert.NotContains(t, stderr, "Failure")
			assert.True(t, isFormatted(0), "the file written before the interrupt stays")
			assert.False(t, isFormatted(1), "a file was written after the interrupt")
		})
	}
}

func runFormatContext(t *testing.T, ctx context.Context, dir string, args ...string) (int, string, string) {
	t.Helper()
	t.Chdir(dir)
	var stdout, stderr bytes.Buffer
	code := runCLIWithWriters(ctx, append([]string{"easyp", "format"}, args...), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// Files are formatted in parallel, yet the first broken file in path order
// is reported, the output keeps that order and nothing is written.
func TestFormatManyFilesKeepsOrderAndReportsFirstFailure(t *testing.T) {
	dir := t.TempDir()
	for i := range 64 {
		writeCLITestFile(t, dir, fmt.Sprintf("f%02d.proto", i), fmt.Sprintf("syntax=\"proto3\";\nmessage M%d{}\n", i))
	}
	var want strings.Builder
	for i := range 64 {
		fmt.Fprintf(&want, "syntax = \"proto3\";\n\nmessage M%d {}\n", i)
	}

	code, stdout, stderr := runFormat(t, dir)

	require.Equal(t, api.ExitCodeOK, code, stderr)
	assert.Equal(t, want.String(), stdout)

	writeCLITestFile(t, dir, "f50.proto", brokenProto)
	writeCLITestFile(t, dir, "f20.proto", brokenProto)

	code, stdout, stderr = runFormat(t, dir, "-w")

	assert.Equal(t, api.ExitCodeError, code)
	assert.Empty(t, stdout)
	assert.True(t, strings.HasPrefix(stderr, "Failure: f20.proto:1:1:"), stderr)
	content, err := os.ReadFile(filepath.Join(dir, "f00.proto"))
	require.NoError(t, err)
	assert.Equal(t, "syntax=\"proto3\";\nmessage M0{}\n", string(content))
}

func TestFormatInProcessExitCodes(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want int
	}{
		{name: "formatted", args: []string{"--exit-code", "a/ok.proto"}, want: api.ExitCodeOK},
		{name: "unformatted with exit code", args: []string{"--exit-code", "a"}, want: api.ExitCodeFindings},
		{name: "usage failure", args: []string{"-w", "-o", "out"}, want: api.ExitCodeError},
		{name: "parse error", args: []string{"broken"}, want: api.ExitCodeError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := layoutFormatCase(t, formatModeCase{files: modeFiles})
			writeCLITestFile(t, dir, "broken/b.proto", brokenProto)

			code, _, stderr := runFormat(t, dir, tc.args...)

			assert.Equal(t, tc.want, code, stderr)
		})
	}
}

// Usage errors print nothing to stdout and one "Failure: <message>" line to
// stderr, with exit code 2.
func TestFormatUsageErrorsPrintOneFailureLine(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		{name: "two paths", args: []string{"a", "sub"}},
		{name: "unknown long flag", args: []string{"--bogus"}},
		{name: "unknown short flag", args: []string{"-x"}},
		{name: "output without value", args: []string{"-o"}},
		{name: "path without value", args: []string{"--path"}},
		{name: "exclude path without value", args: []string{"--exclude-path"}},
		{name: "stdin filepath without value", args: []string{"--stdin-filepath"}},
		{name: "invalid bool", args: []string{"--write=maybe"}},
		{name: "flag after path", args: []string{"a", "-w"}},
		{name: "unknown flag with a line break", args: []string{"--bo\ngus"}},
		{name: "bad flag syntax with a line break", args: []string{"---\nx"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := layoutFormatCase(t, formatModeCase{files: modeFiles})

			code, stdout, stderr := runFormat(t, dir, tc.args...)

			assert.Equal(t, api.ExitCodeError, code, stderr)
			assert.Empty(t, stdout)
			assert.True(t, strings.HasPrefix(stderr, "Failure: "), stderr)
			assert.Equal(t, 1, strings.Count(stderr, "\n"), "one failure line: %s", stderr)
		})
	}
}

// A control character in a path given by the user is escaped, so that the
// failure stays on one line.
func TestFormatPathWithLineBreakPrintsOneFailureLine(t *testing.T) {
	dir := t.TempDir()

	code, stdout, stderr := runFormat(t, dir, "absent\npath")

	assert.Equal(t, api.ExitCodeError, code, stderr)
	assert.Empty(t, stdout)
	assert.True(t, strings.HasPrefix(stderr, "Failure: "), stderr)
	assert.Equal(t, 1, strings.Count(stderr, "\n"), "one failure line: %s", stderr)
	assert.Contains(t, stderr, `absent\npath`, "the line break is escaped")
	if runtime.GOOS != "windows" {
		// Windows rejects a line break in a file name before selection
		// decides the path has no .proto files.
		assert.Equal(t, `Failure: Module "path: "absent\npath"" had no .proto files`+"\n", stderr)
	}
}

func TestFormatUnreadableFilePrintsOneFailureLine(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a file permission the user cannot bypass")
	}
	dir := t.TempDir()
	writeCLITestFile(t, dir, "a.proto", unformattedProto)
	require.NoError(t, os.Chmod(filepath.Join(dir, "a.proto"), 0))

	code, stdout, stderr := runFormat(t, dir)

	assert.Equal(t, api.ExitCodeError, code, stderr)
	assert.Empty(t, stdout)
	assert.True(t, strings.HasPrefix(stderr, "Failure: "), stderr)
	assert.Equal(t, 1, strings.Count(stderr, "\n"), "one failure line: %s", stderr)
}
