package rules_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/easyp-tech/easyp/internal/rules"
)

func TestFieldNotRequired_Message(t *testing.T) {
	t.Parallel()
	rule := &rules.FieldNotRequired{}
	assert.Equal(t, "field should not be required", rule.Message())
}

func TestFieldNotRequired_Validate(t *testing.T) {
	t.Parallel()

	t.Run("proto2_required_fields_flagged", func(t *testing.T) {
		t.Parallel()
		info := parseRuleProtoInfo(t, "req.proto", `syntax = "proto2";
package demo;

message Outer {
  required string id = 1;
  optional string note = 2;
  repeated int32 tags = 3;

  message Inner {
    required int64 count = 1;
  }
}
`, nil)
		rule := &rules.FieldNotRequired{}
		issues, err := rule.Validate(info)
		require.NoError(t, err)
		require.Len(t, issues, 2)
		assert.Equal(t, "FIELD_NOT_REQUIRED", issues[0].RuleName)
		assert.Equal(t, "id", issues[0].SourceName)
		assert.Equal(t, 5, issues[0].Position.Line)
		assert.Equal(t, "count", issues[1].SourceName)
		assert.Equal(t, 10, issues[1].Position.Line)
	})

	t.Run("proto2_optional_and_proto3_allowed", func(t *testing.T) {
		t.Parallel()
		rule := &rules.FieldNotRequired{}
		for _, tc := range []struct {
			name, src string
		}{
			{"proto2", `syntax = "proto2"; package demo; message Ok { optional string id = 1; repeated int32 values = 2; }`},
			{"proto3", `syntax = "proto3"; package demo; message Ok { string id = 1; optional string note = 2; repeated int32 values = 3; }`},
		} {
			issues, err := rule.Validate(parseRuleProtoInfo(t, tc.name+".proto", tc.src, nil))
			require.NoError(t, err)
			assert.Empty(t, issues, tc.name)
		}
	})
}
