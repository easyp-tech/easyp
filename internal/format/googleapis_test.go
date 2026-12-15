package format_test

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/easyp-tech/easyp/internal/format"
	"github.com/easyp-tech/easyp/internal/format/reference"
)

// googleapisManifest holds the SHA-256 of what the pinned buf prints for
// every .proto file of a pinned googleapis commit. The header line records
// the commit and the buf version; hashes are never written by hand:
// regenerate with `task format:googleapis:update`.
const googleapisManifest = "testdata/googleapis.sha256"

// googleapisEnv names the googleapis checkout to compare with the manifest
// (`task format:googleapis` fetches and caches it). Without it the test is
// skipped, so `go test ./...` needs neither the checkout nor buf.
const googleapisEnv = "EASYP_FORMAT_GOOGLEAPIS"

// TestGoogleapisMatchesManifest checks that easyp format prints every file of
// the pinned googleapis checkout exactly like the pinned buf, by comparing
// output hashes with the stored manifest; buf itself is not needed. No file
// of the pinned commit hits the buf defects EasyP fixes (deviations 6-9),
// so every hash is buf's.
func TestGoogleapisMatchesManifest(t *testing.T) {
	dir := os.Getenv(googleapisEnv)
	if dir == "" {
		t.Skipf("%s is not set; run task format:googleapis", googleapisEnv)
	}
	commit := gitHead(t, dir)

	if *update {
		writeGoogleapisManifest(t, dir, commit)
		return
	}

	header, want := readGoogleapisManifest(t)
	require.Equal(t, googleapisHeader(commit), header,
		"the checkout or the pinned buf differs from the manifest; fetch the commit in the header or regenerate the manifest")

	files := protoFiles(t, dir)
	got := hashOutputs(t, dir, files)

	var problems []string
	for _, name := range files {
		if _, ok := want[name]; !ok {
			problems = append(problems, name+": not in the manifest")
		}
	}
	for _, name := range slices.Sorted(maps.Keys(want)) {
		switch h, ok := got[name]; {
		case !ok:
			problems = append(problems, name+": missing from the checkout")
		case h != want[name]:
			problems = append(problems, name+": easyp "+h+", buf "+want[name])
		}
	}
	if len(problems) > 0 {
		const limit = 20
		shown := problems[:min(len(problems), limit)]
		t.Fatalf("%d of %d files differ from the pinned buf's output:\n%s", len(problems), len(want), strings.Join(shown, "\n"))
	}
}

func googleapisHeader(commit string) string {
	return fmt.Sprintf("# googleapis %s formatted by buf %s", commit, reference.Load().Buf.Version)
}

func gitHead(t *testing.T, dir string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "git", "-C", dir, "rev-parse", "HEAD").Output()
	require.NoError(t, err, "%s must be a git checkout of googleapis", dir)
	return strings.TrimSpace(string(out))
}

// protoFiles returns the slash-separated paths of the .proto files under
// dir, sorted.
func protoFiles(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if d.IsDir() || filepath.Ext(path) != ".proto" {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	require.NoError(t, err)
	require.NotEmpty(t, files)
	slices.Sort(files)
	return files
}

// hashOutputs formats files in parallel and returns the SHA-256 of each
// output, or the error message for files EasyP does not format.
func hashOutputs(t *testing.T, dir string, files []string) map[string]string {
	t.Helper()
	hashes := make(map[string]string, len(files))
	var mu sync.Mutex
	var wg sync.WaitGroup
	work := make(chan string)
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for name := range work {
				h := formatHash(dir, name)
				mu.Lock()
				hashes[name] = h
				mu.Unlock()
			}
		})
	}
	for _, name := range files {
		work <- name
	}
	close(work)
	wg.Wait()
	return hashes
}

func formatHash(dir, name string) string {
	src, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	if err != nil {
		return "error: " + err.Error()
	}
	out, err := format.Source(src)
	if err != nil {
		return "error: " + err.Error()
	}
	return sha256Hex(out)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func readGoogleapisManifest(t *testing.T) (string, map[string]string) {
	t.Helper()
	data, err := os.ReadFile(googleapisManifest)
	require.NoError(t, err, "manifest is missing; generate it with task format:googleapis:update")
	sc := bufio.NewScanner(bytes.NewReader(data))
	require.True(t, sc.Scan(), "empty manifest")
	header := sc.Text()
	hashes := map[string]string{}
	for sc.Scan() {
		hash, name, ok := strings.Cut(sc.Text(), "  ")
		require.True(t, ok, "malformed manifest line %q", sc.Text())
		hashes[name] = hash
	}
	require.NoError(t, sc.Err())
	return header, hashes
}

// writeGoogleapisManifest formats the checkout with the pinned buf and
// records the hash of each output file, in the format of sha256sum.
func writeGoogleapisManifest(t *testing.T, dir, commit string) {
	t.Helper()
	out := t.TempDir()
	cmd := exec.CommandContext(t.Context(), reference.Buf(t), "format", ".", "-o", out)
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, string(output))

	var manifest bytes.Buffer
	manifest.WriteString(googleapisHeader(commit) + "\n")
	for _, name := range protoFiles(t, out) {
		data, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(name)))
		require.NoError(t, err)
		fmt.Fprintf(&manifest, "%s  %s\n", sha256Hex(data), name)
	}
	require.NoError(t, os.WriteFile(googleapisManifest, manifest.Bytes(), 0o644))
}
