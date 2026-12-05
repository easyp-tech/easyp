package v1

import (
	"strings"
	"testing"

	"github.com/easyp-tech/easyp/internal/config"
)

func TestParseGenerate(t *testing.T) {
	got, err := ParseGenerate(strings.NewReader(`version: v1
inputs:
  modules: [proto/user]
managed:
  go:
    package_prefix: github.com/acme/gen/go
plugins:
  - name: go
    out: ./gen/go
    opts:
      paths: source_relative
`))
	if err != nil {
		t.Fatal(err)
	}
	if got.Inputs.Modules[0].Module != "proto/user" || got.Plugins[0].Name != "go" || got.Managed.Go.PackagePrefix == nil || *got.Managed.Go.PackagePrefix != "github.com/acme/gen/go" {
		t.Fatalf("unexpected generator: %#v", got)
	}
}

func TestParseGenerateRejectsLegacySections(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{
			name: "legacy_generate_inputs",
			raw:  "version: v1\ngenerate:\n  inputs: []\nplugins:\n  - name: python\n    out: ./gen\n",
		},
		{
			name: "legacy_generate_section",
			raw:  "version: v1\ngenerate:\n  modules: [proto/user]\nplugins:\n  - name: python\n    out: ./gen\n",
		},
		{
			name: "legacy_options_section",
			raw:  "version: v1\noptions:\n  go:\n    package_prefix: github.com/acme/gen\nplugins:\n  - name: go\n    out: ./gen\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseGenerate(strings.NewReader(tc.raw)); err == nil {
				t.Fatalf("v1 must reject %s", tc.name)
			}
			if !config.HasErrors(ValidateGenerateYAML([]byte(tc.raw))) {
				t.Fatalf("ValidateGenerateYAML must reject %s", tc.name)
			}
		})
	}
}

func TestManagedModeEffectiveEnabled(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want bool
	}{
		{name: "omitted", raw: "version: v1\nplugins: []\n", want: false},
		{name: "explicit_true", raw: "version: v1\nmanaged:\n  enabled: true\n", want: true},
		{name: "explicit_false_with_override", raw: "version: v1\nmanaged:\n  enabled: false\n  override:\n    - file_option: go_package_prefix\n      value: example.com/gen\n", want: false},
		{name: "override_without_enabled", raw: "version: v1\nmanaged:\n  override:\n    - file_option: go_package_prefix\n      value: example.com/gen\n", want: true},
		{name: "disable_without_enabled_or_go_prefix", raw: "version: v1\nmanaged:\n  disable:\n    - module: example.com/dep\n", want: true},
		{name: "go_prefix_only", raw: "version: v1\nmanaged:\n  go:\n    package_prefix: example.com/gen\n", want: false},
		{name: "go_prefix_with_disable", raw: "version: v1\nmanaged:\n  go:\n    package_prefix: example.com/gen\n  disable:\n    - file_option: go_package\n      path: legacy/\n", want: false},
		{name: "go_prefix_with_override", raw: "version: v1\nmanaged:\n  go:\n    package_prefix: example.com/gen\n  override:\n    - file_option: java_package_prefix\n      value: com.acme\n", want: true},
		{name: "empty_override_list", raw: "version: v1\nmanaged:\n  override: []\n", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseGenerate(strings.NewReader(tt.raw))
			if err != nil {
				t.Fatalf("ParseGenerate(%s): %v", tt.name, err)
			}
			if got.Managed.EffectiveEnabled() != tt.want {
				t.Fatalf("EffectiveEnabled() = %v, want %v", got.Managed.EffectiveEnabled(), tt.want)
			}
		})
	}
}

func TestParseGenerateRejectsInvalidManagedRule(t *testing.T) {
	_, err := ParseGenerate(strings.NewReader("version: v1\nmanaged:\n  enabled: true\n  override:\n    - file_option: go_package_prefix\n"))
	if err == nil {
		t.Fatal("managed override without a value was accepted")
	}
}

func TestParseGenerateListOptions(t *testing.T) {
	got, err := ParseGenerate(strings.NewReader("version: v1\nplugins:\n  - name: go\n    out: ./gen\n    opts: [paths=source_relative]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Plugins[0].Opts["paths"][0] != "source_relative" {
		t.Fatalf("unexpected opts: %#v", got.Plugins[0].Opts)
	}
}

func TestParseGenerateDefaultsVersion(t *testing.T) {
	got, err := ParseGenerate(strings.NewReader("plugins:\n  - name: python\n    out: ./gen\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != "v1" {
		t.Fatalf("version = %q", got.Version)
	}
}

func TestRemotePluginRequiresPinnedVersion(t *testing.T) {
	if _, err := ParseGenerate(strings.NewReader("version: v1\nplugins:\n  - remote: localhost:8080/python\n    out: gen\n")); err == nil {
		t.Fatal("unpinned remote plugin was accepted")
	}
	got, err := ParseGenerate(strings.NewReader("version: v1\nplugins:\n  - remote: localhost:8080/python\n    version: v1.2.3\n    out: gen\n"))
	if err != nil || got.Plugins[0].Version != "v1.2.3" {
		t.Fatalf("pinned remote plugin rejected: %v, %#v", err, got)
	}
	if _, err := ParseGenerate(strings.NewReader("version: v1\nplugins:\n  - name: python\n    version: v1.2.3\n    out: gen\n")); err == nil {
		t.Fatal("unverifiable local plugin version was accepted")
	}
}
