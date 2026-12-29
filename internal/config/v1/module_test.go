package v1

import (
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsModuleManifestAcceptsParsedSyntax(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		raw  string
	}{
		{name: "spaces", raw: "module github.com/acme/user\n"},
		{name: "tab", raw: "module\tgithub.com/acme/user\n"},
		{name: "unicode whitespace", raw: "module\u00a0github.com/acme/user\n"},
		{name: "comments", raw: "// comment\n\n\tmodule\tgithub.com/acme/user // comment\n"},
		{name: "roots before module", raw: "roots api\nmodule github.com/acme/user\n"},
		{name: "require block before module", raw: "require (\n github.com/acme/common v1.0.0\n)\nmodule github.com/acme/user\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := ParseModule(strings.NewReader(tt.raw))
			require.NoError(t, err)
			assert.True(t, IsModuleManifest([]byte(tt.raw)))
		})
	}
}

func TestIsModuleManifestKeepsLegacySyntax(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		raw  string
	}{
		{name: "empty", raw: "\n// comment\n"},
		{name: "direct", raw: "direct (\n github.com/acme/common@v1.0.0\n)\n"},
		{name: "module dependency", raw: "direct (\n module\n)\n"},
		{name: "malformed direct", raw: "direct (\n module github.com/acme/user\n)\n"},
		{name: "replace", raw: "replace module@v1.0.0 => ./local\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.False(t, IsModuleManifest([]byte(tt.raw)))
		})
	}
}

func TestIsModuleManifestPreservesV1ParseErrors(t *testing.T) {
	t.Parallel()

	raw := "module github.com/acme/user\nunknown directive\n"
	assert.True(t, IsModuleManifest([]byte(raw)))
	_, err := ParseModule(strings.NewReader(raw))
	require.ErrorContains(t, err, "unknown directive")
}

func TestParseModuleRoots(t *testing.T) {
	got, err := ParseModule(strings.NewReader(`// schema module
module github.com/acme/user
roots (
  api
  shared // comment
)
`))
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "github.com/acme/user" || !reflect.DeepEqual(got.Roots, []string{"api", "shared"}) {
		t.Fatalf("unexpected module: %#v", got)
	}
}

func TestParseModuleDefaultRoot(t *testing.T) {
	got, err := ParseModule(strings.NewReader("module github.com/acme/user\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Roots, []string{"."}) {
		t.Fatalf("roots = %v", got.Roots)
	}
}

func TestParseModuleUnversionedRequirements(t *testing.T) {
	got, err := ParseModule(strings.NewReader("module example.com/app\nrequire example.com/repo/foo\nrequire (\n  example.com/repo/bar\n)\n"))
	require.NoError(t, err)
	require.Equal(t, []Requirement{{Module: "example.com/repo/foo"}, {Module: "example.com/repo/bar"}}, got.Requires)
}

func TestParseModuleRejectsUnknownDirective(t *testing.T) {
	if _, err := ParseModule(strings.NewReader("module github.com/acme/user\nplugin go\n")); err == nil {
		t.Fatal("expected unknown directive error")
	}
}

func TestParseModuleHTTPSIdentity(t *testing.T) {
	got, err := ParseModule(strings.NewReader("module https://example.com/acme/user.git\nrequire https://example.com/acme/common.git v1.2.3 // indirect\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "https://example.com/acme/user.git" || len(got.Requires) != 1 || got.Requires[0].Module != "https://example.com/acme/common.git" {
		t.Fatalf("unexpected module: %#v", got)
	}
}

func TestTrimModuleIdentityTrailingSlash(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "canonical_unchanged", input: "github.com/acme/contracts", want: "github.com/acme/contracts"},
		{name: "single_trailing_slash", input: "gitlab.company.ru/async-schema-registry/", want: "gitlab.company.ru/async-schema-registry"},
		{name: "multiple_trailing_slashes", input: "github.com/googleapis/googleapis///", want: "github.com/googleapis/googleapis"},
		{name: "major_suffix_with_slash", input: "github.com/acme/repo/v2/", want: "github.com/acme/repo/v2"},
		{name: "https_url_with_slash", input: "https://github.com/acme/repo.git/foo/", want: "https://github.com/acme/repo.git/foo"},
		{name: "bare_root_preserved", input: "/", want: "/"},
		{name: "multiple_root_slashes_collapse_to_bare_root", input: "///", want: "/"},
		{name: "bare_scheme_preserved", input: "https://", want: "https://"},
		{name: "scheme_with_extra_slash_collapses_to_bare_scheme", input: "https:///", want: "https://"},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, TrimModuleIdentityTrailingSlash(tt.input))
		})
	}
}

func TestParseModuleRejectsTrailingSlashIdentity(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		raw     string
		wantErr string
	}{
		{
			name:    "module_trailing_slash",
			raw:     "module gitlab.company.ru/async-schema-registry/\n",
			wantErr: `protobuf.mod:1: module module identity "gitlab.company.ru/async-schema-registry/" must not end with '/'; use gitlab.company.ru/async-schema-registry`,
		},
		{
			name:    "require_trailing_slash",
			raw:     "module example.com/app\nrequire github.com/googleapis/googleapis/\n",
			wantErr: `protobuf.mod:2: require module identity "github.com/googleapis/googleapis/" must not end with '/'; use github.com/googleapis/googleapis`,
		},
		{
			name:    "replace_trailing_slash",
			raw:     "module example.com/app\nreplace github.com/acme/common/ => ../common\n",
			wantErr: `protobuf.mod:2: replace module identity "github.com/acme/common/" must not end with '/'; use github.com/acme/common`,
		},
		{
			name:    "bare_root_slash",
			raw:     "module /\n",
			wantErr: `protobuf.mod:1: module module identity "/" must not end with '/'`,
		},
		{
			name:    "bare_scheme_slash",
			raw:     "module https://\n",
			wantErr: `protobuf.mod:1: module module identity "https://" must not end with '/'`,
		},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := ParseModule(strings.NewReader(tt.raw))
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}
