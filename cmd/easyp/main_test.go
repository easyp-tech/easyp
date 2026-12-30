package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v2"

	"github.com/easyp-tech/easyp/internal/api"
	"github.com/easyp-tech/easyp/internal/lsp"
)

func TestConfigFlagIsCommandLocal(t *testing.T) {
	t.Parallel()

	app := newApp()

	for _, flag := range app.Flags {
		require.NotContains(t, flag.Names(), "config")
		require.NotContains(t, flag.Names(), "cfg")
	}
	withConfig := map[string]bool{"lint": true, "breaking": true, "generate": true, "validate-config": true, "lsp": true}
	for _, command := range app.Commands {
		var names []string
		for _, flag := range command.Flags {
			names = append(names, flag.Names()...)
		}
		if withConfig[command.Name] {
			require.Contains(t, names, "config", command.Name)
		} else {
			require.NotContains(t, names, "config", command.Name)
		}
	}
}

func TestGlobalConfigFlagIsRejected(t *testing.T) {
	t.Parallel()

	app := newApp()
	app.Writer, app.ErrWriter = io.Discard, io.Discard

	err := app.Run([]string{"easyp", "--cfg", "easyp.yaml", "lint"})

	require.ErrorContains(t, err, "flag provided but not defined: -cfg")
}

func TestHandleCLIError(t *testing.T) {
	t.Parallel()

	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()

	tests := []struct {
		name           string
		ctx            context.Context
		err            error
		wantCode       int
		wantStderr     string
		wantStderrNull bool
	}{
		{
			name:           "signal_canceled_returns_130",
			ctx:            canceledCtx,
			err:            context.Canceled,
			wantCode:       api.ExitCodeInterrupted,
			wantStderrNull: true,
		},
		{
			name: "silent_findings_exit_returns_1_without_stderr",
			ctx:  t.Context(),
			err: &api.ExitError{
				Code:   api.ExitCodeFindings,
				Err:    api.ErrHasLintIssue,
				Silent: true,
			},
			wantCode:       api.ExitCodeFindings,
			wantStderrNull: true,
		},
		{
			name: "silent_logged_error_returns_2_without_duplicate_stderr",
			ctx:  t.Context(),
			err: &api.ExitError{
				Code:   api.ExitCodeError,
				Err:    errors.New("already logged"),
				Silent: true,
			},
			wantCode:       api.ExitCodeError,
			wantStderrNull: true,
		},
		{
			name: "non_silent_exit_error_prints_message",
			ctx:  t.Context(),
			err: &api.ExitError{
				Code:   api.ExitCodeError,
				Err:    errors.New("explicit cli error"),
				Silent: false,
			},
			wantCode:   api.ExitCodeError,
			wantStderr: "explicit cli error",
		},
		{
			name:       "urfave_exit_coder_preserves_code_and_message",
			ctx:        t.Context(),
			err:        cli.Exit("custom exit message", 7),
			wantCode:   7,
			wantStderr: "custom exit message",
		},
		{
			name:       "ordinary_error_returns_2_and_logs",
			ctx:        t.Context(),
			err:        errors.New("config read failed"),
			wantCode:   api.ExitCodeError,
			wantStderr: "config read failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var stderr bytes.Buffer
			code := handleCLIError(tt.ctx, tt.err, &stderr)

			assert.Equal(t, tt.wantCode, code)
			if tt.wantStderrNull {
				assert.Empty(t, stderr.String())
				return
			}
			assert.Contains(t, stderr.String(), tt.wantStderr)
		})
	}
}

func TestWrappedGitExitKeepsCommandDiagnostic(t *testing.T) {
	t.Parallel()
	err := exec.CommandContext(t.Context(), "git", "rev-parse", "--verify", "invalid..ref").Run()
	var failure *exec.ExitError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, 128, failure.ExitCode())
	var stderr bytes.Buffer
	code := handleCLIError(t.Context(), fmt.Errorf("cannot fetch pinned dependency: %w", err), &stderr)
	assert.Equal(t, api.ExitCodeError, code)
	assert.Contains(t, stderr.String(), "cannot fetch pinned dependency")
}

// TestRunCLIExitCodes exercises the centralized Unix exit-code contract
// (0 success, 1 findings, 2 error) in-process across CLI commands.
// Cases use t.Chdir and therefore stay sequential.
func TestRunCLIExitCodes(t *testing.T) {
	const minimalLintPolicy = "version: v1\nlinters:\n  default: MINIMAL\n  enable:\n    - FILE_LOWER_SNAKE_CASE\n"

	tests := []struct {
		name  string
		setup func(t *testing.T, dir string)
		args  []string
		check func(t *testing.T, code int, stdout, stderr string)
	}{
		{
			name: "lint_clean_exits_0",
			setup: func(t *testing.T, dir string) {
				writeCLITestFile(t, dir, "easyp.yaml", minimalLintPolicy)
				writeCLITestFile(t, dir, "example_pkg/clean_file.proto", "syntax = \"proto3\";\n\npackage example_pkg;\n\nmessage CleanFile {\n  string name = 1;\n}\n")
			},
			args: []string{"easyp", "lint", "--path", "."},
			check: func(t *testing.T, code int, stdout, stderr string) {
				assert.Equal(t, api.ExitCodeOK, code)
				assert.Empty(t, stdout)
				assert.NotContains(t, stderr, "level=ERROR")
			},
		},
		{
			name: "lint_finding_exits_1_without_wrapper_error_on_stderr",
			setup: func(t *testing.T, dir string) {
				writeCLITestFile(t, dir, "easyp.yaml", minimalLintPolicy)
				writeCLITestFile(t, dir, "example_pkg/Bad_File.proto", "syntax = \"proto3\";\n\npackage example_pkg;\n\nmessage CleanFile {\n  string name = 1;\n}\n")
			},
			args: []string{"easyp", "lint", "--path", "."},
			check: func(t *testing.T, code int, stdout, stderr string) {
				assert.Equal(t, api.ExitCodeFindings, code)
				assert.Contains(t, stdout, "FILE_LOWER_SNAKE_CASE")
				assert.NotContains(t, stderr, "level=ERROR")
				assert.NotContains(t, stderr, api.ErrHasLintIssue.Error())
			},
		},
		{
			name: "lint_compile_remark_exits_1_without_wrapper_error_on_stderr",
			setup: func(t *testing.T, dir string) {
				writeCLITestFile(t, dir, "easyp.yaml", minimalLintPolicy)
				writeCLITestFile(t, dir, "example_pkg/req.proto", "syntax = \"proto3\";\n\npackage example_pkg;\n\nmessage Req {\n  required string name = 1;\n}\n")
			},
			args: []string{"easyp", "lint", "--path", "."},
			check: func(t *testing.T, code int, stdout, stderr string) {
				assert.Equal(t, api.ExitCodeFindings, code)
				assert.Contains(t, stdout, "(COMPILE)")
				assert.NotContains(t, stderr, "level=ERROR")
				assert.NotContains(t, stderr, api.ErrHasLintIssue.Error())
			},
		},
		{
			name: "lint_missing_import_exits_2_logged_once",
			setup: func(t *testing.T, dir string) {
				writeCLITestFile(t, dir, "easyp.yaml", minimalLintPolicy)
				writeCLITestFile(t, dir, "root.proto", "syntax = \"proto3\";\n\npackage example_pkg;\n\nimport \"missing.proto\";\n")
			},
			args: []string{"easyp", "lint", "--path", "."},
			check: func(t *testing.T, code int, stdout, stderr string) {
				assert.Equal(t, api.ExitCodeError, code)
				assert.Empty(t, stdout)
				assert.Contains(t, stderr, "Cannot import file")
				assert.Contains(t, stderr, "missing.proto")
				assert.Equal(t, 1, strings.Count(stderr, "Cannot import file"))
			},
		},
		{
			name: "lint_syntax_error_exits_2",
			setup: func(t *testing.T, dir string) {
				writeCLITestFile(t, dir, "easyp.yaml", minimalLintPolicy)
				writeCLITestFile(t, dir, "broken.proto", "syntax = \"proto3\";\n\npackage example_pkg;\n\nmessage Broken {\n")
			},
			args: []string{"easyp", "lint", "--path", "."},
			check: func(t *testing.T, code int, stdout, stderr string) {
				assert.Equal(t, api.ExitCodeError, code)
				assert.Empty(t, stdout)
				assert.NotEmpty(t, stderr)
			},
		},
		{
			name: "lint_invalid_config_exits_2",
			setup: func(t *testing.T, dir string) {
				writeCLITestFile(t, dir, "easyp.yaml", "version: v1\nlinters:\n  unknown: true\n")
			},
			args: []string{"easyp", "lint", "--path", "."},
			check: func(t *testing.T, code int, stdout, stderr string) {
				assert.Equal(t, api.ExitCodeError, code)
				assert.Empty(t, stdout)
				assert.NotEmpty(t, stderr)
			},
		},
		{
			name: "validate_config_valid_exits_0",
			setup: func(t *testing.T, dir string) {
				writeCLITestFile(t, dir, "easyp.yaml", "version: v1\n")
			},
			args: []string{"easyp", "validate-config", "--config", "easyp.yaml"},
			check: func(t *testing.T, code int, stdout, stderr string) {
				assert.Equal(t, api.ExitCodeOK, code)
				var report struct {
					Valid bool `json:"valid"`
				}
				require.NoError(t, json.Unmarshal([]byte(stdout), &report))
				assert.True(t, report.Valid)
				assert.Empty(t, stderr)
			},
		},
		{
			name: "validate_config_invalid_exits_1_with_empty_stderr",
			setup: func(t *testing.T, dir string) {
				writeCLITestFile(t, dir, "easyp.yaml", "linters:\n  unknown: true\n")
			},
			args: []string{"easyp", "validate-config", "--config", "easyp.yaml"},
			check: func(t *testing.T, code int, stdout, stderr string) {
				assert.Equal(t, api.ExitCodeFindings, code)
				var report struct {
					Valid bool `json:"valid"`
				}
				require.NoError(t, json.Unmarshal([]byte(stdout), &report))
				assert.False(t, report.Valid)
				assert.Empty(t, stderr)
			},
		},
		{
			name: "validate_config_missing_file_exits_2",
			setup: func(t *testing.T, dir string) {
			},
			args: []string{"easyp", "validate-config", "--config", "nonexistent.yaml"},
			check: func(t *testing.T, code int, stdout, stderr string) {
				assert.Equal(t, api.ExitCodeError, code)
				assert.Empty(t, stdout)
				assert.NotEmpty(t, stderr)
			},
		},
		{
			name: "ls_files_clean_exits_0",
			setup: func(t *testing.T, dir string) {
				writeCLITestFile(t, dir, "protobuf.mod", "module example.com/app\n")
				writeCLITestFile(t, dir, "valid.proto", "syntax = \"proto3\";\nimport \"google/protobuf/timestamp.proto\";\n")
			},
			args: []string{"easyp", "ls-files"},
			check: func(t *testing.T, code int, stdout, stderr string) {
				assert.Equal(t, api.ExitCodeOK, code)
				assert.Contains(t, stdout, "valid.proto")
				assert.Empty(t, stderr)
			},
		},
		{
			name: "ls_files_collected_errors_exits_1_with_empty_stderr",
			setup: func(t *testing.T, dir string) {
				writeCLITestFile(t, dir, "protobuf.mod", "module example.com/app\n")
				writeCLITestFile(t, dir, "missing.proto", "syntax = \"proto3\";\nimport \"absent.proto\";\n")
			},
			args: []string{"easyp", "ls-files"},
			check: func(t *testing.T, code int, stdout, stderr string) {
				assert.Equal(t, api.ExitCodeFindings, code)
				var report struct {
					Errors []struct {
						Code string `json:"code"`
					} `json:"errors"`
				}
				require.NoError(t, json.Unmarshal([]byte(stdout), &report))
				require.Len(t, report.Errors, 1)
				assert.Equal(t, "import_not_found", report.Errors[0].Code)
				assert.Empty(t, stderr)
			},
		},
		{
			name: "breaking_finding_exits_1_with_empty_stderr",
			setup: func(t *testing.T, dir string) {
				initBreakingGitRepo(t, dir, "syntax = \"proto3\";\npackage example.v1;\nmessage User {\n  string id = 1;\n  string name = 2;\n}\n")
				writeCLITestFile(t, dir, "user.proto", "syntax = \"proto3\";\npackage example.v1;\nmessage User {\n  string id = 1;\n}\n")
			},
			args: []string{"easyp", "breaking", "--against", "HEAD"},
			check: func(t *testing.T, code int, stdout, stderr string) {
				assert.Equal(t, api.ExitCodeFindings, code)
				assert.Contains(t, stdout, "FIELD_NO_DELETE")
				assert.Empty(t, stderr)
			},
		},
		{
			name: "breaking_missing_git_ref_exits_2_logged_once",
			setup: func(t *testing.T, dir string) {
				initBreakingGitRepo(t, dir, "syntax = \"proto3\";\npackage example.v1;\nmessage User {\n  string id = 1;\n}\n")
			},
			args: []string{"easyp", "breaking", "--against", "nonexistent-ref"},
			check: func(t *testing.T, code int, stdout, stderr string) {
				assert.Equal(t, api.ExitCodeError, code)
				assert.Empty(t, stdout)
				assert.Contains(t, stderr, "Cannot find git ref")
				assert.Contains(t, stderr, "nonexistent-ref")
				assert.Equal(t, 1, strings.Count(stderr, "Cannot find git ref"))
			},
		},
		{
			name: "breaking_without_git_repo_exits_2_logged_once",
			setup: func(t *testing.T, dir string) {
				writeCLITestFile(t, dir, "easyp.yaml", "version: v1\nbreaking:\n  categories:\n    - FILE\n")
				writeCLITestFile(t, dir, "user.proto", "syntax = \"proto3\";\npackage example.v1;\nmessage User {\n  string id = 1;\n}\n")
			},
			args: []string{"easyp", "breaking", "--against", "HEAD"},
			check: func(t *testing.T, code int, stdout, stderr string) {
				assert.Equal(t, api.ExitCodeError, code)
				assert.Empty(t, stdout)
				assert.Contains(t, stderr, "Repository does not exist in current directory")
				assert.Equal(t, 1, strings.Count(stderr, "Repository does not exist in current directory"))
			},
		},
		{
			name: "unknown_flag_exits_2",
			setup: func(t *testing.T, dir string) {
			},
			args: []string{"easyp", "--cfg", "easyp.yaml", "lint"},
			check: func(t *testing.T, code int, stdout, stderr string) {
				assert.Equal(t, api.ExitCodeError, code)
				assert.NotEmpty(t, stderr)
			},
		},
		{
			name: "generate_without_config_exits_2",
			setup: func(t *testing.T, dir string) {
			},
			args: []string{"easyp", "generate"},
			check: func(t *testing.T, code int, stdout, stderr string) {
				assert.Equal(t, api.ExitCodeError, code)
				assert.NotEmpty(t, stderr)
			},
		},
		{
			name: "frozen_mutating_command_exits_2",
			setup: func(t *testing.T, dir string) {
				writeCLITestFile(t, dir, "protobuf.mod", "module example.com/app\n")
				writeCLITestFile(t, dir, "protobuf.lock", "version: v1\n")
			},
			args: []string{"easyp", "--frozen", "mod", "tidy"},
			check: func(t *testing.T, code int, stdout, stderr string) {
				assert.Equal(t, api.ExitCodeError, code)
				assert.NotEmpty(t, stderr)
			},
		},
		{
			name: "build_clean_compile_check_exits_0",
			setup: func(t *testing.T, dir string) {
				writeCLITestFile(t, dir, "protobuf.mod", "module example.com/app\nroots proto\n")
				writeCLITestFile(t, dir, "proto/app/v1/app.proto", "syntax = \"proto3\";\npackage app.v1;\nmessage App { string id = 1; }\n")
			},
			args: []string{"easyp", "build"},
			check: func(t *testing.T, code int, stdout, stderr string) {
				assert.Equal(t, api.ExitCodeOK, code)
				assert.Empty(t, stdout)
				assert.NotContains(t, stderr, "level=ERROR")
			},
		},
		{
			name: "build_stdout_json_exits_0_with_clean_stdout",
			setup: func(t *testing.T, dir string) {
				writeCLITestFile(t, dir, "protobuf.mod", "module example.com/app\nroots proto\n")
				writeCLITestFile(t, dir, "proto/app/v1/app.proto", "syntax = \"proto3\";\npackage app.v1;\nmessage App { string id = 1; }\n")
			},
			args: []string{"easyp", "build", "--output-format", "json", "-o", "-"},
			check: func(t *testing.T, code int, stdout, stderr string) {
				assert.Equal(t, api.ExitCodeOK, code)
				assert.Contains(t, stdout, `"app/v1/app.proto"`)
				assert.NotContains(t, stdout, "level=")
			},
		},
		{
			name: "build_compile_error_exits_2",
			setup: func(t *testing.T, dir string) {
				writeCLITestFile(t, dir, "protobuf.mod", "module example.com/app\n")
				writeCLITestFile(t, dir, "broken.proto", "syntax = \"proto3\";\npackage app.v1;\nmessage App { Missing x = 1; }\n")
			},
			args: []string{"easyp", "build"},
			check: func(t *testing.T, code int, stdout, stderr string) {
				assert.Equal(t, api.ExitCodeError, code)
				assert.Empty(t, stdout)
				assert.Contains(t, stderr, "Missing")
			},
		},
		{
			name: "build_frozen_without_lock_exits_2",
			setup: func(t *testing.T, dir string) {
				writeCLITestFile(t, dir, "protobuf.mod", "module example.com/app\n")
				writeCLITestFile(t, dir, "app.proto", "syntax = \"proto3\";\npackage app.v1;\nmessage App {}\n")
			},
			args: []string{"easyp", "build", "--frozen"},
			check: func(t *testing.T, code int, stdout, stderr string) {
				assert.Equal(t, api.ExitCodeError, code)
				assert.Empty(t, stdout)
				assert.Contains(t, stderr, "protobuf.lock")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			tt.setup(t, dir)
			t.Chdir(dir)

			var stdout, stderr bytes.Buffer
			code := runCLIWithWriters(t.Context(), tt.args, &stdout, &stderr)
			tt.check(t, code, stdout.String(), stderr.String())
		})
	}
}

func writeCLITestFile(t *testing.T, root, rel, content string) {
	t.Helper()

	fullPath := filepath.Join(root, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(fullPath), 0o700))
	require.NoError(t, os.WriteFile(fullPath, []byte(content), 0o600))
}

func initBreakingGitRepo(t *testing.T, dir, protoContent string) {
	t.Helper()

	writeCLITestFile(t, dir, "easyp.yaml", "version: v1\nbreaking:\n  categories:\n    - FILE\n")
	writeCLITestFile(t, dir, "user.proto", protoContent)
	runGitInDir(t, dir, "init")
	runGitInDir(t, dir, "config", "user.name", "EasyP Test")
	runGitInDir(t, dir, "config", "user.email", "test@example.com")
	runGitInDir(t, dir, "add", ".")
	runGitInDir(t, dir, "commit", "-m", "initial")
}

func runGitInDir(t *testing.T, dir string, args ...string) {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %v failed: %s", args, out)
}

func TestLSPCommandHelpAndStdio(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	var stdout, stderr bytes.Buffer
	code := runCLIWithWriters(t.Context(), []string{"easyp", "lsp", "--help"}, &stdout, &stderr)
	require.Equal(t, api.ExitCodeOK, code)
	require.Contains(t, stdout.String(), "easyp lsp")
	require.Empty(t, stderr.String())

	// Verify real stdio transport emits only Content-Length JSON-RPC frames and keeps stderr empty.
	origStdin := os.Stdin
	inR, inW, err := os.Pipe()
	require.NoError(t, err)
	os.Stdin = inR
	defer func() {
		os.Stdin = origStdin
		_ = inR.Close()
	}()

	var rpcOut, rpcErr bytes.Buffer
	clientTransport := lsp.NewTransport(bytes.NewReader(nil), inW)
	initID := json.RawMessage("1")
	shutID := json.RawMessage("2")
	require.NoError(t, clientTransport.WriteMessage(map[string]any{
		"jsonrpc": "2.0",
		"id":      &initID,
		"method":  "initialize",
		"params":  map[string]any{"rootUri": lsp.PathToURI(dir)},
	}))
	require.NoError(t, clientTransport.WriteMessage(map[string]any{
		"jsonrpc": "2.0",
		"id":      &shutID,
		"method":  "shutdown",
	}))
	require.NoError(t, clientTransport.SendNotification("exit", nil))
	require.NoError(t, inW.Close())

	code = runCLIWithWriters(t.Context(), []string{"easyp", "lsp"}, &rpcOut, &rpcErr)
	require.Equal(t, api.ExitCodeOK, code)
	require.Empty(t, rpcErr.String())
	require.True(t, strings.HasPrefix(rpcOut.String(), "Content-Length: "), "stdout must start with LSP header, got: %q", rpcOut.String())

	respTransport := lsp.NewTransport(&rpcOut, io.Discard)
	first, err := respTransport.ReadMessage()
	require.NoError(t, err)
	require.Contains(t, string(first), `"definitionProvider":true`)
	second, err := respTransport.ReadMessage()
	require.NoError(t, err)
	require.Contains(t, string(second), `"id":2`)
}
