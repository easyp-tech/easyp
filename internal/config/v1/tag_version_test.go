package v1

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeTagVersion(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		input  string
		want   string
		wantOK bool
	}{
		{name: "prefixed", input: "v1.2.3", want: "v1.2.3", wantOK: true},
		{name: "prerelease", input: "v1.2.3-rc.1", want: "v1.2.3-rc.1", wantOK: true},
		{name: "numeric", input: "0.0.326", want: "v0.0.326", wantOK: true},
		{name: "numeric_prerelease", input: "1.2.3-rc.1", want: "v1.2.3-rc.1", wantOK: true},
		{name: "branch", input: "main"},
		{name: "short_version", input: "1.2"},
		{name: "leading_zero", input: "01.2.3"},
		{name: "incompatible", input: "v2.0.0+incompatible"},
		{name: "pseudo", input: "v0.0.0-20260101123456-0123456789abcdef0123456789abcdef01234567"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := NormalizeTagVersion(tt.input)
			require.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestCommitPin(t *testing.T) {
	t.Parallel()
	commit := "0123456789abcdef0123456789abcdef01234567"
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr string
	}{
		{name: "full_sha", input: strings.ToUpper(commit), want: commit},
		{name: "pseudo", input: "v0.0.0-20260829113941-" + commit, want: commit},
		{name: "semantic_tag", input: "v1.2.3"},
		{name: "numeric_tag", input: "0.0.326"},
		{name: "branch", input: "main"},
		{name: "short_pseudo", input: "v0.0.0-20260101123456-0123456", wantErr: "full Git commit"},
		{name: "impossible_timestamp", input: "v0.0.0-20261301123456-" + commit, wantErr: "Parse"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := CommitPin(tt.input)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
