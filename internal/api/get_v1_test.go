package api

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v2"

	"github.com/easyp-tech/easyp/internal/modules"
)

func TestGetAddsDirectAndTransitiveRequirements(t *testing.T) {
	repository := filepath.Join(t.TempDir(), "contracts")
	foo := filepath.Join(repository, "foo")
	bar := filepath.Join(repository, "bar")
	baz := filepath.Join(repository, "baz")
	for name, body := range map[string]string{
		"foo/protobuf.mod":    fmt.Sprintf("module %s\nroots proto\nrequire %s\n", foo, bar),
		"foo/proto/foo.proto": "syntax = \"proto3\";\npackage foo.v1;\nimport \"bar.proto\";\nmessage Foo { bar.v1.Bar bar = 1; }\n",
		"bar/protobuf.mod":    fmt.Sprintf("module %s\nroots proto\nrequire %s\n", bar, baz),
		"bar/proto/bar.proto": "syntax = \"proto3\";\npackage bar.v1;\nimport \"baz.proto\";\nmessage Bar { baz.v1.Baz baz = 1; }\n",
		"baz/protobuf.mod":    fmt.Sprintf("module %s\nroots proto\n", baz),
		"baz/proto/baz.proto": "syntax = \"proto3\";\npackage baz.v1;\nmessage Baz {}\n",
	} {
		path := filepath.Join(repository, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(body), 0o644))
	}
	runTestGit(t, repository, "init", "-q")
	runTestGit(t, repository, "add", ".")
	runTestGit(t, repository, "-c", "user.name=EasyP Test", "-c", "user.email=test@example.com", "commit", "-qm", "initial")

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "proto"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "protobuf.mod"), []byte("module example.com/app\nroots proto\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "proto", "app.proto"), []byte("syntax = \"proto3\";\nimport \"foo.proto\";\n"), 0o644))
	t.Setenv("EASYPPATH", filepath.Join(t.TempDir(), "cache"))
	t.Chdir(root)
	app := &cli.App{Commands: []*cli.Command{(Get{}).Command(), (Mod{}).Command()}, Metadata: map[string]any{}}
	args := []string{"easyp", "get", foo}
	require.NoError(t, app.Run(args))

	manifest, err := os.ReadFile(filepath.Join(root, "protobuf.mod"))
	require.NoError(t, err)
	require.Contains(t, string(manifest), "require "+foo+"\n")
	require.NotContains(t, string(manifest), "require "+foo+" // indirect")
	lock, err := modules.ReadLock(filepath.Join(root, "protobuf.lock"))
	require.NoError(t, err)
	require.Len(t, lock.Modules, 3)
	for _, entry := range lock.Modules {
		require.True(t, entry.Source == foo || entry.Source == bar || entry.Source == baz)
		require.Equal(t, entry.Commit, entry.Version)
		require.True(t, strings.HasPrefix(entry.Hash, "h1:"))
		if entry.Source == bar || entry.Source == baz {
			require.Contains(t, string(manifest), "require "+entry.Source+" // indirect\n")
		}
	}

	require.NoError(t, app.Run(args))
	again, err := os.ReadFile(filepath.Join(root, "protobuf.mod"))
	require.NoError(t, err)
	require.Equal(t, string(manifest), string(again))
	require.NoError(t, app.Run([]string{"easyp", "mod", "tidy"}))
	afterTidy, err := os.ReadFile(filepath.Join(root, "protobuf.mod"))
	require.NoError(t, err)
	require.Equal(t, string(manifest), string(afterTidy))
}

func TestParseV1GetRequirement(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		input   string
		module  string
		version string
		wantErr string
	}{
		{name: "nested URL", input: "https://github.com/acme/repo.git/foo", module: "https://github.com/acme/repo.git/foo"},
		{name: "tag", input: "github.com/acme/repo/foo@v1.2.3", module: "github.com/acme/repo/foo", version: "v1.2.3"},
		{name: "numeric_tag", input: "github.com/acme/repo@0.0.326", module: "github.com/acme/repo", version: "v0.0.326"},
		{name: "numeric_legacy_major", input: "github.com/acme/repo@2.0.0", module: "github.com/acme/repo", version: "v2.0.0"},
		{name: "commit", input: "github.com/acme/repo@" + strings.Repeat("a", 40), module: "github.com/acme/repo", version: strings.Repeat("a", 40)},
		{name: "named tag", input: "github.com/acme/repo@common-protos-1_3_1", module: "github.com/acme/repo", version: "common-protos-1_3_1"},
		{name: "tag with slash", input: "github.com/acme/repo@schemas/stable", module: "github.com/acme/repo", version: "schemas/stable"},
		{name: "SSH authority", input: "ssh://git@example.com/acme/repo", module: "ssh://git@example.com/acme/repo"},
		{name: "SSH authority and tag", input: "ssh://git@example.com/acme/repo@schemas/stable", module: "ssh://git@example.com/acme/repo", version: "schemas/stable"},
		{name: "legacy major query", input: "github.com/acme/repo@v2.26.1", module: "github.com/acme/repo", version: "v2.26.1"},
		{name: "native major query", input: "github.com/acme/repo/v2@v2.26.1", module: "github.com/acme/repo/v2", version: "v2.26.1"},
		{name: "trailing slash trimmed", input: "github.com/googleapis/googleapis/", module: "github.com/googleapis/googleapis"},
		{name: "trailing slash with named tag", input: "github.com/googleapis/googleapis/@common-protos-1_3_1", module: "github.com/googleapis/googleapis", version: "common-protos-1_3_1"},
		{name: "trailing slash on major suffix", input: "github.com/acme/repo/v2/@v2.26.1", module: "github.com/acme/repo/v2", version: "v2.26.1"},
		{name: "trailing slash on HTTPS URL", input: "https://github.com/acme/repo.git/foo/", module: "https://github.com/acme/repo.git/foo"},
		{name: "bare slash rejected", input: "/", wantErr: "invalid module identity"},
		{name: "bare scheme rejected", input: "https://", wantErr: "invalid module identity"},
		{name: "empty version", input: "github.com/acme/repo@", wantErr: "expected a version"},
		{name: "invalid module", input: "github.com/acme/../repo", wantErr: "invalid Git module identity"},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseV1GetRequirement(tt.input)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.module, got.Module)
			require.Equal(t, tt.version, got.Version)
		})
	}
}

func TestGetPromotesIndirectAndPinsExplicitCommit(t *testing.T) {
	dependency := filepath.Join(t.TempDir(), "dependency")
	require.NoError(t, os.MkdirAll(dependency, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dependency, "protobuf.mod"), []byte("module "+dependency+"\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dependency, "dep.proto"), []byte("syntax = \"proto3\";\nmessage Dep {}\n"), 0o644))
	runTestGit(t, dependency, "init", "-q")
	runTestGit(t, dependency, "add", ".")
	runTestGit(t, dependency, "-c", "user.name=EasyP Test", "-c", "user.email=test@example.com", "commit", "-qm", "initial")
	first := strings.TrimSpace(runTestGit(t, dependency, "rev-parse", "HEAD"))
	require.NoError(t, os.WriteFile(filepath.Join(dependency, "dep.proto"), []byte("syntax = \"proto3\";\nmessage Dep { string id = 1; }\n"), 0o644))
	runTestGit(t, dependency, "add", ".")
	runTestGit(t, dependency, "-c", "user.name=EasyP Test", "-c", "user.email=test@example.com", "commit", "-qm", "update")
	latest := strings.TrimSpace(runTestGit(t, dependency, "rev-parse", "HEAD"))

	root := t.TempDir()
	manifest := fmt.Sprintf("module example.com/app\nrequire (\n  %s %s // indirect\n)\n", dependency, first)
	require.NoError(t, os.WriteFile(filepath.Join(root, "protobuf.mod"), []byte(manifest), 0o644))
	t.Setenv("EASYPPATH", filepath.Join(t.TempDir(), "cache"))
	t.Chdir(root)
	app := &cli.App{Commands: []*cli.Command{(Get{}).Command()}, Metadata: map[string]any{}}
	require.NoError(t, app.Run([]string{"easyp", "get", dependency + "@" + latest}))
	updated, err := os.ReadFile(filepath.Join(root, "protobuf.mod"))
	require.NoError(t, err)
	require.Contains(t, string(updated), dependency+" "+latest+"\n")
	require.NotContains(t, string(updated), "// indirect")
	lock, err := modules.ReadLock(filepath.Join(root, "protobuf.lock"))
	require.NoError(t, err)
	require.Len(t, lock.Modules, 1)
	require.Equal(t, latest, lock.Modules[0].Commit)
}

func TestGetRejectsBadArgumentWithoutChangingManifest(t *testing.T) {
	// The CLI finds protobuf.mod through the process working directory.
	tests := []struct {
		name    string
		input   string
		wantErr string
	}{
		{name: "empty_tag", input: "github.com/acme/repo@", wantErr: "expected a version"},
		{name: "invalid_identity", input: "github.com/acme/../repo", wantErr: "invalid Git module identity"},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			manifest := []byte("module example.com/app\n")
			require.NoError(t, os.WriteFile(filepath.Join(root, "protobuf.mod"), manifest, 0o644))
			t.Chdir(root)
			app := &cli.App{Commands: []*cli.Command{(Get{}).Command()}, Metadata: map[string]any{}}

			err := app.Run([]string{"easyp", "get", tt.input})

			require.ErrorContains(t, err, tt.wantErr)
			current, err := os.ReadFile(filepath.Join(root, "protobuf.mod"))
			require.NoError(t, err)
			require.Equal(t, manifest, current)
			_, err = os.Stat(filepath.Join(root, "protobuf.lock"))
			require.ErrorIs(t, err, os.ErrNotExist)
		})
	}
}

func TestGetResolutionFailureLeavesManifestAndLockUnchanged(t *testing.T) {
	dependency := filepath.Join(t.TempDir(), "dependency")
	require.NoError(t, os.MkdirAll(dependency, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dependency, "protobuf.mod"), []byte("module "+dependency+"\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dependency, "dep.proto"), []byte("syntax = \"proto3\";\nmessage Dep {}\n"), 0o644))
	runTestGit(t, dependency, "init", "-q")
	runTestGit(t, dependency, "add", ".")
	runTestGit(t, dependency, "-c", "user.name=EasyP Test", "-c", "user.email=test@example.com", "commit", "-qm", "initial")

	root := t.TempDir()
	manifest := []byte("module example.com/app\n")
	require.NoError(t, os.WriteFile(filepath.Join(root, "protobuf.mod"), manifest, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "app.proto"), []byte("syntax = \"proto3\";\nimport \"missing.proto\";\n"), 0o644))
	t.Setenv("EASYPPATH", filepath.Join(t.TempDir(), "cache"))
	t.Chdir(root)
	app := &cli.App{Commands: []*cli.Command{(Get{}).Command()}, Metadata: map[string]any{}}
	err := app.Run([]string{"easyp", "get", dependency})
	require.ErrorContains(t, err, "cannot resolve imports")
	require.ErrorContains(t, err, "easyp mod tidy")
	current, err := os.ReadFile(filepath.Join(root, "protobuf.mod"))
	require.NoError(t, err)
	require.Equal(t, manifest, current)
	_, err = os.Stat(filepath.Join(root, "protobuf.lock"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestGetMultipleModulesAtomicallyResolvesMultiDependencyProject(t *testing.T) {
	depA := filepath.Join(t.TempDir(), "dep-a")
	require.NoError(t, os.MkdirAll(filepath.Join(depA, "google", "type"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(depA, "google", "type", "date.proto"), []byte("syntax = \"proto3\";\npackage google.type;\nmessage Date { int32 year = 1; }\n"), 0o644))
	runTestGit(t, depA, "init", "-q")
	runTestGit(t, depA, "add", ".")
	runTestGit(t, depA, "-c", "user.name=EasyP Test", "-c", "user.email=test@example.com", "commit", "-qm", "initial")

	depB := filepath.Join(t.TempDir(), "dep-b")
	require.NoError(t, os.MkdirAll(filepath.Join(depB, "validate"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(depB, "protobuf.mod"), []byte("module "+depB+"\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(depB, "validate", "validate.proto"), []byte("syntax = \"proto3\";\npackage validate;\nmessage Rules { bool required = 1; }\n"), 0o644))
	runTestGit(t, depB, "init", "-q")
	runTestGit(t, depB, "add", ".")
	runTestGit(t, depB, "-c", "user.name=EasyP Test", "-c", "user.email=test@example.com", "commit", "-qm", "initial")
	runTestGit(t, depB, "tag", "release-2026-12")
	depBCommit := strings.TrimSpace(runTestGit(t, depB, "rev-parse", "HEAD"))

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "proto", "route", "v1"), 0o755))
	initialManifest := []byte("module example.com/app\nroots proto\n")
	require.NoError(t, os.WriteFile(filepath.Join(root, "protobuf.mod"), initialManifest, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "proto", "route", "v1", "order.proto"), []byte(
		"syntax = \"proto3\";\npackage route.v1;\nimport \"google/type/date.proto\";\nimport \"validate/validate.proto\";\nmessage Order { google.type.Date date = 1; validate.Rules rules = 2; }\n",
	), 0o644))

	t.Setenv("EASYPPATH", filepath.Join(t.TempDir(), "cache"))
	t.Chdir(root)
	app := &cli.App{Commands: []*cli.Command{(Get{}).Command()}, Metadata: map[string]any{}}

	// Getting only one dependency fails import resolution and rolls back cleanly.
	singleErr := app.Run([]string{"easyp", "get", depA + "/"})
	require.ErrorContains(t, singleErr, "cannot resolve imports")
	require.ErrorContains(t, singleErr, "easyp get <mod1> <mod2>")
	unchanged, err := os.ReadFile(filepath.Join(root, "protobuf.mod"))
	require.NoError(t, err)
	require.Equal(t, initialManifest, unchanged)
	_, err = os.Stat(filepath.Join(root, "protobuf.lock"))
	require.ErrorIs(t, err, os.ErrNotExist)

	// Getting both dependencies together (with trailing slash and named tag) resolves atomically.
	require.NoError(t, app.Run([]string{"easyp", "get", depA + "/", depB + "@release-2026-12"}))

	updated, err := os.ReadFile(filepath.Join(root, "protobuf.mod"))
	require.NoError(t, err)
	require.Contains(t, string(updated), depA+"\n")
	require.NotContains(t, string(updated), depA+"/")
	require.Contains(t, string(updated), depB+" "+depBCommit+"\n")

	lock, err := modules.ReadLock(filepath.Join(root, "protobuf.lock"))
	require.NoError(t, err)
	require.Len(t, lock.Modules, 2)
}

func TestGetMultiArgumentValidationGuards(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{
			name:    "no_arguments",
			args:    []string{"easyp", "get"},
			wantErr: "get expects at least one module",
		},
		{
			name:    "duplicate_module_arguments",
			args:    []string{"easyp", "get", "github.com/acme/repo/", "github.com/acme/repo@v1.0.0"},
			wantErr: `duplicate module "github.com/acme/repo" in get arguments`,
		},
		{
			name:    "import_root_with_multiple_modules",
			args:    []string{"easyp", "get", "--import-root", "proto", "github.com/acme/a", "github.com/acme/b"},
			wantErr: "--import-root requires a single module argument",
		},
		{
			name:    "second_argument_invalid_aborts_before_fetch",
			args:    []string{"easyp", "get", "example.invalid/unreachable/repo", "github.com/acme/../bad"},
			wantErr: "invalid Git module identity",
		},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			manifest := []byte("module example.com/app\n")
			require.NoError(t, os.WriteFile(filepath.Join(root, "protobuf.mod"), manifest, 0o644))
			cache := filepath.Join(root, "cache-must-not-be-created")
			t.Setenv("EASYPPATH", cache)
			t.Chdir(root)
			app := &cli.App{Commands: []*cli.Command{(Get{}).Command()}, Metadata: map[string]any{}}

			err := app.Run(tt.args)
			require.ErrorContains(t, err, tt.wantErr)

			current, readErr := os.ReadFile(filepath.Join(root, "protobuf.mod"))
			require.NoError(t, readErr)
			require.Equal(t, manifest, current)
			require.NoFileExists(t, filepath.Join(root, "protobuf.lock"))
			require.NoDirExists(t, cache)
		})
	}
}
