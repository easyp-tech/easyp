package scripts

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// With RESULTS the report of an earlier run is rendered from what that run
// stored: its environment, run counts and file counts, not the current
// machine's, and without the tools needed only to measure.
func TestBenchFormatRendersStoredResults(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the script needs bash")
	}
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("the script needs jq")
	}
	t.Parallel()
	results := t.TempDir()
	metadata := `{
  "easyp": "abc1234 (easyp test)",
  "buf": "1.75.0",
  "go": "go1.0-stored",
  "hyperfine": "9.9.9",
  "googleapis": "886464f687986b8b38392d83957a5a2ead4dcf71",
  "os": "Stored OS",
  "cpu": "Stored CPU",
  "cores": "3",
  "warmup": 1,
  "runs": 2,
  "files": {"http.proto": 1, "testdata": 41, "googleapis": 4242}
}`
	require.NoError(t, os.WriteFile(filepath.Join(results, "metadata.json"), []byte(metadata), 0o644))
	for _, name := range []string{"http.proto", "testdata", "googleapis"} {
		for _, scenario := range []string{"unformatted", "formatted"} {
			report := `{"results": [{"command": "buf", "times": [0.002, 0.004]}, {"command": "easyp", "times": [0.001, 0.001]}]}`
			path := filepath.Join(results, fmt.Sprintf("%s.%s.json", name, scenario))
			require.NoError(t, os.WriteFile(path, []byte(report), 0o644))
		}
	}
	cmd := exec.CommandContext(t.Context(), "bash", "bench-format.sh")
	// No buf, Go or hyperfine is needed to render stored results.
	cmd.Env = append(os.Environ(), "RESULTS="+results, "BUF=/nonexistent/buf", "GOOGLEAPIS=/nonexistent/googleapis")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	err := cmd.Run()

	require.NoError(t, err, stderr.String())
	report := stdout.String()
	for _, want := range []string{
		"| easyp | abc1234 (easyp test) |",
		"| Go | go1.0-stored |",
		"| hyperfine | 9.9.9 |",
		"| OS | Stored OS |",
		"| CPU | Stored CPU |",
		"| Cores | 3 |",
		"| Runs | warmup 1, 2 runs |",
		"| testdata | unformatted | 41 | 3 | 1 | 0.333 |",
		"| googleapis | formatted | 4242 |",
	} {
		assert.True(t, strings.Contains(report, want), "report lacks %q:\n%s", want, report)
	}
}

// Results of a run that stored no metadata are refused rather than reported
// with the current machine's environment.
func TestBenchFormatRefusesResultsWithoutMetadata(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the script needs bash")
	}
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("the script needs jq")
	}
	t.Parallel()
	cmd := exec.CommandContext(t.Context(), "bash", "bench-format.sh")
	cmd.Env = append(os.Environ(), "RESULTS="+t.TempDir())
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	err := cmd.Run()

	require.Error(t, err)
	assert.Empty(t, stdout.String())
	assert.Contains(t, stderr.String(), "metadata.json")
}
