package rules_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/easyp-tech/easyp/internal/rules"
)

func TestSyntaxSpecified_Message(t *testing.T) {
	t.Parallel()
	rule := &rules.SyntaxSpecified{}
	assert.Equal(t, "syntax should be specified", rule.Message())
}

func TestSyntaxSpecified_Validate(t *testing.T) {
	t.Parallel()

	rule := &rules.SyntaxSpecified{}

	t.Run("missing_syntax_flagged", func(t *testing.T) {
		t.Parallel()
		info := parseRuleProtoInfo(t, "missing.proto", `package demo; message Item { optional string id = 1; }`, nil)
		issues, err := rule.Validate(info)
		require.NoError(t, err)
		require.Len(t, issues, 1)
		assert.Equal(t, "SYNTAX_SPECIFIED", issues[0].RuleName)
		assert.Equal(t, "missing.proto", issues[0].SourceName)
		assert.Equal(t, 1, issues[0].Position.Line)
		assert.Equal(t, 1, issues[0].Position.Column)
	})

	t.Run("proto2_proto3_and_edition_allowed", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name, src string
		}{
			{"proto2", `syntax = "proto2"; package demo; message Item { optional string id = 1; }`},
			{"proto3", `syntax = "proto3"; package demo; message Item { string id = 1; }`},
			{"edition2023", `edition = "2023"; package demo; message Item { string id = 1; }`},
		} {
			issues, err := rule.Validate(parseRuleProtoInfo(t, tc.name+".proto", tc.src, nil))
			require.NoError(t, err)
			assert.Empty(t, issues, tc.name)
		}
	})
}
