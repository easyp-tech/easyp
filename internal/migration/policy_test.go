package migration

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	v1 "github.com/easyp-tech/easyp/internal/config/v1"
	"github.com/easyp-tech/easyp/internal/core/path_helpers"
	"github.com/easyp-tech/easyp/internal/rules"
)

func TestBreakingIgnorePreservesLegacyLiteralSemantics(t *testing.T) {
	t.Parallel()
	legacy, _, err := parseLegacy([]byte("breaking: {ignore: [generated, '*']}\n"))
	require.NoError(t, err)
	raw, err := convertPolicy(legacy)
	require.NoError(t, err)
	var p v1.Policy
	require.NoError(t, yaml.Unmarshal(raw, &p))
	matchesAny := func(file string) bool {
		for _, pattern := range p.Breaking.Ignore {
			matcher, err := path_helpers.NewPathMatcher(pattern)
			require.NoError(t, err)
			if matcher.Matches(file) {
				return true
			}
		}
		return false
	}
	assert.True(t, matchesAny("generated/a.proto"))
	assert.False(t, matchesAny("generated_other/a.proto"))
	assert.True(t, matchesAny("*/a.proto"))
	assert.False(t, matchesAny("other/a.proto"))
}

func TestExclusionsPreserveLegacyLiteralAndPrefixSemantics(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, input string
		match, miss []string
	}{
		{name: "directory", input: "lint: {ignore: [generated]}", match: []string{"generated/a.proto"}, miss: []string{"generated_extra/a.proto", "generated.proto"}},
		{name: "literal_star", input: "lint: {ignore: ['*']}", match: []string{"*/a.proto"}, miss: []string{"a.proto", "other/a.proto"}},
		{name: "literal_bracket", input: "lint: {ignore: ['[foo]']}", match: []string{"[foo]/a.proto"}, miss: []string{"f/a.proto"}},
		{name: "prefix", input: "lint: {ignore_only: {SERVICE_SUFFIX: [generated]}}", match: []string{"generated/a.proto", "generated_extra/a.proto", "generated.proto"}, miss: []string{"other/a.proto"}},
		{name: "slash_prefix", input: "lint: {ignore_only: {SERVICE_SUFFIX: ['foo.proto/']}}", match: []string{"foo.proto/a.proto", "foo.proto/a/b.proto"}, miss: []string{"foo.proto", "foo.proto2/a.proto"}},
		{name: "prefix_literal_question", input: "lint: {ignore_only: {SERVICE_SUFFIX: ['foo?']}}", match: []string{"foo?.proto", "foo?bar/a.proto"}, miss: []string{"fooX.proto"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			legacy, _, err := parseLegacy([]byte(tt.input))
			require.NoError(t, err)
			raw, err := convertPolicy(legacy)
			require.NoError(t, err)
			var p v1.Policy
			require.NoError(t, yaml.Unmarshal(raw, &p))
			for _, file := range tt.match {
				rules, all, err := p.Linters.ExclusionsForPath(file)
				require.NoError(t, err)
				assert.True(t, all || len(rules) > 0, file)
			}
			for _, file := range tt.miss {
				rules, all, err := p.Linters.ExclusionsForPath(file)
				require.NoError(t, err)
				assert.False(t, all || len(rules) > 0, file)
			}
		})
	}
}

func TestPolicyBlocksImplicitInheritance(t *testing.T) {
	t.Parallel()
	raw, err := convertPolicy(legacyConfig{})
	require.NoError(t, err)
	var mapping map[string]any
	require.NoError(t, yaml.Unmarshal(raw, &mapping))
	for _, key := range []string{"linters", "breaking"} {
		assert.Contains(t, mapping, key)
	}
	assert.NotContains(t, mapping, "linters_settings")
	assert.NotContains(t, mapping, "issues")
}

func TestUnknownLegacyFieldsAreReportedAndIgnored(t *testing.T) {
	t.Parallel()
	legacy, warnings, err := parseLegacy([]byte("breaking: {ignore_unstable: true}\n"))
	require.NoError(t, err)
	assert.Empty(t, legacy.Breaking.Ignore)
	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0], "config.breaking.ignore_unstable")
	assert.Contains(t, warnings[0], "ignored by v0")
}

func TestLegacyCompatibilityMetadata(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		input       string
		want        string
		wantDeps    int
		wantVersion string
	}{
		{name: "version", input: "version: v1alpha\n", want: "legacy version \"v1alpha\"", wantVersion: "v1alpha"},
		{name: "nullable deps", input: "deps:\n", want: "empty dependency list"},
		{name: "unknown nested key", input: "lint: {use: [DEFAULT], future_key: true}\n", want: "config.lint.future_key"},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg, warnings, err := parseLegacy([]byte(tt.input))
			require.NoError(t, err)
			assert.Equal(t, tt.wantVersion, cfg.Version)
			assert.Len(t, cfg.Deps, tt.wantDeps)
			require.NotEmpty(t, warnings)
			assert.Contains(t, strings.Join(warnings, "\n"), tt.want)
		})
	}
}

func TestConvertPolicyFoldsCanonicalPresetsWithExactRuleParity(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		input       string
		wantDefault string
		wantEnable  []string
		wantDisable []string
	}{
		{
			name:        "empty stays NONE",
			input:       "lint: {}\n",
			wantDefault: "NONE",
		},
		{
			name:        "single rule stays NONE",
			input:       "lint: {use: [SERVICE_SUFFIX]}\n",
			wantDefault: "NONE",
			wantEnable:  []string{"SERVICE_SUFFIX"},
		},
		{
			name:        "minimal group",
			input:       "lint: {use: [MINIMAL]}\n",
			wantDefault: "MINIMAL",
		},
		{
			name:        "minimal plus basic",
			input:       "lint: {use: [MINIMAL, BASIC]}\n",
			wantDefault: "BASIC",
		},
		{
			name:        "full standard",
			input:       "lint: {use: [MINIMAL, BASIC, DEFAULT]}\n",
			wantDefault: "STANDARD",
		},
		{
			name:        "standard plus comments and unary_rpc",
			input:       "lint: {use: [MINIMAL, BASIC, DEFAULT, COMMENTS, UNARY_RPC]}\n",
			wantDefault: "STANDARD",
			wantEnable:  []string{"COMMENTS", "UNARY_RPC"},
		},
		{
			name:        "standard with two disabled rules and unary_rpc",
			input:       "lint: {use: [MINIMAL, BASIC, DEFAULT, UNARY_RPC], except: [PACKAGE_DIRECTORY_MATCH, PACKAGE_SAME_DIRECTORY]}\n",
			wantDefault: "STANDARD",
			wantEnable:  []string{"UNARY_RPC"},
			wantDisable: []string{"PACKAGE_DIRECTORY_MATCH", "PACKAGE_SAME_DIRECTORY"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			legacy, _, err := parseLegacy([]byte(tt.input))
			require.NoError(t, err)
			raw, err := convertPolicy(legacy)
			require.NoError(t, err)
			var p v1.Policy
			require.NoError(t, yaml.Unmarshal(raw, &p))
			assert.Equal(t, tt.wantDefault, p.Linters.Default)
			assert.Equal(t, tt.wantEnable, p.Linters.Enable)
			assert.Equal(t, tt.wantDisable, p.Linters.Disable)

			actualCfg, err := p.LintConfig()
			require.NoError(t, err)
			actualRules, _, err := rules.New(actualCfg)
			require.NoError(t, err)
			expectedRules, _, err := rules.New(legacy.Lint)
			require.NoError(t, err)
			assert.ElementsMatch(t, ruleNames(expectedRules), ruleNames(actualRules))
		})
	}
}
