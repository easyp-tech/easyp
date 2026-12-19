package v1

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/easyp-tech/easyp/internal/config"
)

func TestLockSchemaSemanticCoordinates(t *testing.T) {
	t.Parallel()
	valid := lockedRootsYAML("")
	entry := strings.TrimPrefix(valid, "version: v1\nmodules:\n")
	commit := strings.Repeat("a", 40)
	other := strings.Repeat("b", 40)
	bsr := "    bsr:\n      - dependency: {module: buf.build/acme/api, config: buf.yaml}\n        git: {module: github.com/acme/api, version: v1.0.0}\n        resolution: exact\n"
	for _, tt := range []struct {
		name    string
		raw     string
		path    string
		message string
		line    int
	}{
		{name: "duplicate source", raw: valid + entry, path: "modules[1].source", message: "duplicate locked module", line: 7},
		{name: "commit pin mismatch", raw: strings.Replace(valid, "version: v1.0.0", "version: "+other, 1), path: "modules[0].commit", message: "differs from commit", line: 5},
		{name: "major version mismatch", raw: strings.Replace(strings.Replace(valid, "example.test/module", "example.test/module/v2", 1), "version: v1.0.0", "version: v3.0.0", 1), path: "modules[0].version", message: "module example.test/module/v2@v3.0.0", line: 4},
		{name: "invalid SemVer", raw: strings.Replace(valid, "version: v1.0.0", "version: v01.0.0", 1), path: "modules[0].version", message: "invalid locked version", line: 4},
		{name: "invalid BSR origin", raw: valid + strings.Replace(bsr, "config: buf.yaml", "config: ../buf.yaml", 1), path: "modules[0].bsr[0].dependency.config", message: "invalid BSR config path", line: 8},
		{name: "conflicting BSR commits", raw: valid + strings.Replace(bsr, "config: buf.yaml", "config: buf.yaml, reference: "+strings.Repeat("a", 32)+", commit: "+strings.Repeat("b", 32), 1), path: "modules[0].bsr[0].dependency.commit", message: "conflicting BSR commit", line: 8},
		{name: "duplicate BSR origin", raw: valid + bsr + strings.TrimPrefix(bsr, "    bsr:\n"), path: "modules[0].bsr[1].dependency", message: "duplicate BSR binding", line: 11},
		{name: "numeric commit", raw: strings.Replace(valid, commit, strings.Repeat("1", 40), 1), path: "modules[0].commit", message: "want string", line: 5},
		{name: "numeric source", raw: strings.Replace(valid, "example.test/module", "123", 1), path: "modules[0].source", message: "want string", line: 3},
		{name: "null module", raw: "version: v1\nmodules: [null]\n", path: "modules[0]", message: "want object", line: 2},
		{name: "binary root decodes to traversal", raw: lockedRootsYAML("[!!binary Li4vYXBp]"), path: "modules[0].roots[0]", message: "binary scalars are not allowed", line: 7},
		{name: "binary source decodes to different identity", raw: strings.Replace(valid, "example.test/module", "!!binary ZXhhbXBsZS50ZXN0L21vZHVsZQ==", 1), path: "modules[0].source", message: "binary scalars are not allowed", line: 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			issues := ValidateLockYAML([]byte(tt.raw))
			require.NotEmpty(t, issues)
			var found bool
			for _, issue := range issues {
				if strings.Contains(issue.Message, tt.message) && strings.Contains(issue.Message, tt.path) {
					found = true
					assert.Equal(t, config.SeverityError, issue.Severity)
					assert.Equal(t, "yaml_validation", issue.Code)
					assert.Equal(t, tt.line, issue.Line)
					assert.Positive(t, issue.Column)
				}
			}
			require.True(t, found, "missing %s at %s: %v", tt.message, tt.path, issues)
			_, err := ParseLock(strings.NewReader(tt.raw))
			require.ErrorContains(t, err, tt.message)
		})
	}
}

func TestLockSchemaAcceptsValidLiteralLock(t *testing.T) {
	t.Setenv("EASYP_LOCK_TEST", "substituted")
	raw := strings.Replace(lockedRootsYAML("[api]"), "example.test/module", "example.test/$EASYP_LOCK_TEST", 1)
	raw = strings.Replace(raw, "v1.0.0", "v1.2.3-rc.1+build.2", 1)
	lock, err := ParseLock(strings.NewReader(raw))
	require.NoError(t, err)
	require.Len(t, lock.Modules, 1)
	assert.Equal(t, "example.test/$EASYP_LOCK_TEST", lock.Modules[0].Source)
	assert.Empty(t, ValidateLockYAML([]byte(raw)))
	require.NoError(t, lock.Validate())
	marshaled, err := yaml.Marshal(lock)
	require.NoError(t, err)
	roundtrip, err := ParseLock(strings.NewReader(string(marshaled)))
	require.NoError(t, err)
	assert.Equal(t, lock, roundtrip)
}

func TestLockSchemaReportsIndependentModules(t *testing.T) {
	t.Parallel()
	valid := lockedRootsYAML("")
	entry := strings.TrimPrefix(valid, "version: v1\nmodules:\n")
	raw := strings.Replace(valid, "example.test/module", "123", 1) + entry + entry
	issues := ValidateLockYAML([]byte(raw))
	require.NotEmpty(t, issues)
	assert.True(t, config.HasErrors(issues))
	assert.Contains(t, fmt.Sprint(issues), "modules[0].source")
	assert.Contains(t, fmt.Sprint(issues), "modules[2].source")
	assert.Contains(t, fmt.Sprint(issues), "duplicate locked module")
}

func TestLockSchemaRequiresExactlyOneDocument(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name  string
		raw   string
		valid bool
	}{
		{name: "empty"},
		{name: "comment only", raw: "# generated lock\n"},
		{name: "empty document", raw: "---\n"},
		{name: "one document", raw: "version: v1\nmodules: []\n", valid: true},
		{name: "multiple valid documents", raw: "version: v1\n---\nversion: v1\n"},
		{name: "invalid trailing document", raw: "version: v1\n---\nmodules: [\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			issues := ValidateLockYAML([]byte(tt.raw))
			_, err := ParseLock(strings.NewReader(tt.raw))
			assert.Equal(t, tt.valid, !config.HasErrors(issues), "%v", issues)
			assert.Equal(t, tt.valid, err == nil, "%v", err)
		})
	}
}

func TestLockSchemaKeepsRequiredDiagnostic(t *testing.T) {
	t.Parallel()
	raw := strings.Replace(lockedRootsYAML(""), "    commit: "+strings.Repeat("a", 40)+"\n", "", 1)
	issues := ValidateLockYAML([]byte(raw))
	require.Len(t, issues, 1)
	assert.Contains(t, issues[0].Message, "required property \"commit\" is missing")
	assert.Positive(t, issues[0].Line)
	assert.Positive(t, issues[0].Column)
}

func TestLockSchemaAcceptsMergedTextValues(t *testing.T) {
	t.Parallel()
	raw := strings.Replace(lockedRootsYAML("[api]"), "roots: [api]", "<<: {roots: [api]}", 1)
	lock, err := ParseLock(strings.NewReader(raw))
	require.NoError(t, err)
	require.Len(t, lock.Modules, 1)
	assert.Equal(t, []string{"api"}, lock.Modules[0].Roots)
	assert.Empty(t, ValidateLockYAML([]byte(raw)))
	require.NoError(t, lock.Validate())
}

func TestLockSchemaVersionParity(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"v1", "v1.2", "v1.2.3", "v1.2.3-rc.1+build.2", strings.Repeat("a", 40), strings.Repeat("a", 64)} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			raw := strings.Replace(lockedRootsYAML(""), "version: v1.0.0", "version: "+version, 1)
			if IsCommitRef(version) {
				raw = strings.Replace(raw, "commit: "+strings.Repeat("a", 40), "commit: "+version, 1)
			}
			lock, err := ParseLock(strings.NewReader(raw))
			require.NoError(t, err)
			require.NoError(t, lock.Validate())
			require.Empty(t, ValidateLockYAML([]byte(raw)))
		})
	}
}
