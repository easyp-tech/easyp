package rules_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/easyp-tech/easyp/internal/core"
	"github.com/easyp-tech/easyp/internal/rules"
)

func TestEnumZeroValueSuffix_Message(t *testing.T) {
	t.Parallel()

	assert := require.New(t)

	const expMessage = "enum zero value suffix is not valid"

	rule := rules.EnumZeroValueSuffix{}
	message := rule.Message()

	assert.Equal(expMessage, message)
}

func TestEnumZeroValueSuffix_Validate(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		fileName   string
		wantIssues *core.Issue
		wantErr    error
	}{
		// The first values here are numbered 4, not 0, so the suffix rule does not apply.
		"nonzero_first_value": {
			fileName: invalidAuthProto,
			wantErr:  nil,
		},
		"valid": {
			fileName: validAuthProto,
			wantErr:  nil,
		},
	}

	for name, tc := range tests {
		name, tc := name, tc
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, protos := start(t)

			rule := rules.EnumZeroValueSuffix{
				Suffix: "NONE",
			}
			issues, err := rule.Validate(protos[tc.fileName])
			r.ErrorIs(err, tc.wantErr)
			switch {
			case tc.wantIssues != nil:
				r.Contains(issues, *tc.wantIssues)
			case len(issues) > 0:
				r.Empty(issues)
			}
		})
	}
}

func TestEnumZeroValueSuffix_IncludesExpectedSuffixInMessage(t *testing.T) {
	t.Parallel()

	info := parseProto(t, "status.proto", "syntax = \"proto3\";\npackage status.v1;\nenum Status {\n  STATUS_UNSPECIFIED = 0;\n  STATUS_OK = 1;\n}\n")

	issues, err := (&rules.EnumZeroValueSuffix{Suffix: "NONE"}).Validate(info)
	require.NoError(t, err)
	require.Len(t, issues, 1)
	require.Equal(t, `enum zero value suffix is not valid; expected "_NONE"`, issues[0].Message)

	issues, err = (&rules.EnumZeroValueSuffix{Suffix: "_UNSPECIFIED"}).Validate(info)
	require.NoError(t, err)
	require.Empty(t, issues)
}
