package scripts

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const corpusInput = "internal/format/testdata/compat/simple/a.proto"

// corpusRepo creates a repository whose main branch holds one corpus case
// and checks out a branch pr from it.
func corpusRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q", "-b", "main")
	writeRepoFile(t, repo, corpusInput, "syntax = \"proto3\";\n")
	writeRepoFile(t, repo, "internal/format/testdata/compat/simple/a.golden", "syntax = \"proto3\";\n")
	writeRepoFile(t, repo, "internal/format/testdata/deviations/simple/a.golden", "syntax = \"proto3\";\n")
	commitAll(t, repo, "base")
	gitIn(t, repo, "checkout", "-q", "-b", "pr")
	return repo
}

func gitIn(t *testing.T, repo string, args ...string) {
	t.Helper()
	args = append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)
	out, err := exec.CommandContext(t.Context(), "git", args...).CombinedOutput()
	require.NoError(t, err, string(out))
}

func writeRepoFile(t *testing.T, repo, rel, content string) {
	t.Helper()
	path := filepath.Join(repo, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}

func commitAll(t *testing.T, repo, message string) {
	t.Helper()
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-q", "--allow-empty", "-m", message)
}

// runCheckFormatCorpus runs the script in repo with GITHUB_BASE_REF set to
// baseRef, as on a pull request, or unset when baseRef is empty.
func runCheckFormatCorpus(t *testing.T, repo, baseRef string, args ...string) (string, error) {
	t.Helper()
	script, err := filepath.Abs("check-format-corpus.sh")
	require.NoError(t, err)
	cmd := exec.CommandContext(t.Context(), "sh", append([]string{script}, args...)...)
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "GITHUB_BASE_REF="+baseRef)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err = cmd.Run()
	return out.String(), err
}

func TestCheckFormatCorpus(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the script needs a POSIX shell")
	}
	t.Parallel()

	cases := []struct {
		name   string
		change func(t *testing.T, repo string)
		ok     bool
	}{
		{name: "unchanged", change: func(*testing.T, string) {}, ok: true},
		{
			name: "new input and expected outputs",
			change: func(t *testing.T, repo string) {
				writeRepoFile(t, repo, "internal/format/testdata/compat/simple/b.proto", "syntax = \"proto2\";\n")
				writeRepoFile(t, repo, "internal/format/testdata/compat/simple/b.stderr", "Failure: b.proto:1:1:x\n")
			},
			ok: true,
		},
		{
			name: "regenerated expected outputs",
			change: func(t *testing.T, repo string) {
				writeRepoFile(t, repo, "internal/format/testdata/compat/simple/a.golden", "syntax = \"proto2\";\n")
				writeRepoFile(t, repo, "internal/format/testdata/deviations/simple/a.golden", "syntax = \"proto2\";\n")
			},
			ok: true,
		},
		{
			name: "modified input",
			change: func(t *testing.T, repo string) {
				writeRepoFile(t, repo, corpusInput, "syntax = \"proto2\";\n")
			},
		},
		{
			name: "deleted input",
			change: func(t *testing.T, repo string) {
				require.NoError(t, os.Remove(filepath.Join(repo, filepath.FromSlash(corpusInput))))
			},
		},
		{
			name: "renamed input",
			change: func(t *testing.T, repo string) {
				gitIn(t, repo, "mv", corpusInput, "internal/format/testdata/compat/simple/renamed.proto")
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo := corpusRepo(t)
			tc.change(t, repo)
			commitAll(t, repo, "change")

			out, err := runCheckFormatCorpus(t, repo, "", "main")

			if tc.ok {
				require.NoError(t, err, out)
				return
			}
			require.Error(t, err, out)
			assert.Contains(t, out, corpusInput)
		})
	}

	t.Run("base branch from the pull request", func(t *testing.T) {
		t.Parallel()
		repo := corpusRepo(t)
		writeRepoFile(t, repo, corpusInput, "syntax = \"proto2\";\n")
		commitAll(t, repo, "change")
		// The workflow checks out the base branch as a remote-tracking
		// branch.
		gitIn(t, repo, "update-ref", "refs/remotes/origin/main", "main")

		out, err := runCheckFormatCorpus(t, repo, "main")

		require.Error(t, err, out)
		assert.Contains(t, out, corpusInput)
	})

	t.Run("no base branch", func(t *testing.T) {
		t.Parallel()
		repo := corpusRepo(t)
		writeRepoFile(t, repo, corpusInput, "syntax = \"proto2\";\n")
		commitAll(t, repo, "change")

		out, err := runCheckFormatCorpus(t, repo, "")

		require.NoError(t, err, out)
		assert.Contains(t, out, "skipped")
	})

	t.Run("changes on the base branch after the fork point", func(t *testing.T) {
		t.Parallel()
		repo := corpusRepo(t)
		gitIn(t, repo, "checkout", "-q", "main")
		writeRepoFile(t, repo, corpusInput, "syntax = \"proto2\";\n")
		commitAll(t, repo, "main moves on")
		gitIn(t, repo, "checkout", "-q", "pr")

		out, err := runCheckFormatCorpus(t, repo, "", "main")

		require.NoError(t, err, out)
	})
}
