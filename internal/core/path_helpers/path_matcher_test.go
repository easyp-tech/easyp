package path_helpers_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/easyp-tech/easyp/internal/core/path_helpers"
)

func TestPathMatcher(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, pattern, file string
		want                bool
	}{
		{name: "directory", pattern: "generated", file: "generated/nested/a.proto", want: true},
		{name: "directory_boundary", pattern: "generated", file: "generated_other/a.proto"},
		{name: "literal_file", pattern: "generated/a.proto", file: "generated/a.proto", want: true},
		{name: "file_boundary", pattern: "generated/a.proto", file: "generated/a.proto/b.proto"},
		{name: "star", pattern: "generated/*.proto", file: "generated/a.proto", want: true},
		{name: "star_no_separator", pattern: "generated/*.proto", file: "generated/nested/a.proto"},
		{name: "question", pattern: "a?.proto", file: "ab.proto", want: true},
		{name: "class", pattern: "[a-c].proto", file: "b.proto", want: true},
		{name: "negated_class", pattern: "[^a-c].proto", file: "d.proto", want: true},
		{name: "globstar_zero", pattern: "api/**/a.proto", file: "api/a.proto", want: true},
		{name: "globstar_many", pattern: "api/**/a.proto", file: "api/x/y/a.proto", want: true},
		{name: "globstar_suffix", pattern: "api/**", file: "api/x/y/a.proto", want: true},
		{name: "globstar_prefix", pattern: "**/*_internal.proto", file: "a/b/foo_internal.proto", want: true},
		{name: "normalized_directory", pattern: "./generated/", file: "generated/a.proto", want: true},
		{name: "outside_source", pattern: "**", file: "../a.proto"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			matcher, err := path_helpers.NewPathMatcher(tt.pattern)
			require.NoError(t, err)
			assert.Equal(t, tt.want, matcher.Matches(tt.file))
		})
	}
}

func TestNewPathMatcherRejectsInvalidPatterns(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{
		"/tmp/*.proto",
		`C:\temp\*.proto`,
		"C:temp/*.proto",
		`api\*.proto`,
		"../*.proto",
		"api/../*.proto",
		"**/../*.proto",
		"api/[abc.proto",
		"api/[].proto",
		"api/a**/*.proto",
		"api/***/*.proto",
		"api//*.proto",
		".//",
		"api/\x00.proto",
	} {
		t.Run(bad, func(t *testing.T) {
			t.Parallel()
			_, err := path_helpers.NewPathMatcher(bad)
			require.Error(t, err)
		})
	}
}
