package api

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveV1LintPolicyCascadesWholeLintersSection(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		childPolicy    string
		wantDefault    string
		wantIgnore     []string
		wantRuleCount  int
		wantPolicyPath string
	}{
		{
			name:           "child_breaking_only_inherits_parent_linters",
			childPolicy:    "version: v1\nbreaking:\n  categories: [WIRE]\n",
			wantDefault:    "STANDARD",
			wantIgnore:     []string{"generated"},
			wantRuleCount:  1,
			wantPolicyPath: "custom.yaml",
		},
		{
			name:           "child_linters_replaces_entire_section",
			childPolicy:    "version: v1\nlinters:\n  default: MINIMAL\n",
			wantDefault:    "MINIMAL",
			wantIgnore:     nil,
			wantRuleCount:  0,
			wantPolicyPath: "nested/easyp.yaml",
		},
		{
			name:           "child_empty_linters_resets_to_standard",
			childPolicy:    "version: v1\nlinters: {}\n",
			wantDefault:    "STANDARD",
			wantIgnore:     nil,
			wantRuleCount:  0,
			wantPolicyPath: "nested/easyp.yaml",
		},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			child := filepath.Join(root, "nested")
			writeV1GenerateFixture(t, root, "custom.yaml", "version: v1\nlinters:\n  default: STANDARD\n  ignore: [generated]\n  exclude_rules:\n    - path: legacy\n      linters: [SERVICE_SUFFIX]\n")
			writeV1GenerateFixture(t, child, "easyp.yaml", tt.childPolicy)

			policy, policyPath, err := resolveV1LintPolicy(child, root, filepath.Join(root, "custom.yaml"))

			require.NoError(t, err)
			assert.Equal(t, tt.wantDefault, policy.Linters.Default)
			assert.Equal(t, tt.wantIgnore, policy.Linters.Ignore)
			assert.Len(t, policy.Linters.ExcludeRules, tt.wantRuleCount)
			assert.Equal(t, filepath.Join(root, tt.wantPolicyPath), policyPath)
		})
	}
}
