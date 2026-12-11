package build_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/easyp-tech/easyp/internal/build"
	v1 "github.com/easyp-tech/easyp/internal/config/v1"
	"github.com/easyp-tech/easyp/internal/core"
	"github.com/easyp-tech/easyp/internal/logger"
	"github.com/easyp-tech/easyp/internal/modules"
	"github.com/easyp-tech/easyp/internal/sourceview"
)

const testCommitA = "0123456789abcdef0123456789abcdef01234567"
const testHashA = "h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

var _ modules.Cache = (*fakeCache)(nil)

type fakeCache struct {
	installed map[string]struct {
		dir    string
		module v1.Module
	}
	installErr error
}

func (f *fakeCache) Install(_ context.Context, _ v1.Lock) error {
	return f.installErr
}

func (f *fakeCache) Cached(entry v1.LockedModule) (string, v1.Module, error) {
	item, ok := f.installed[entry.Source]
	if !ok {
		return "", v1.Module{}, os.ErrNotExist
	}
	return item.dir, item.module, nil
}

func writeTestFile(t *testing.T, root, rel, content string) string {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
	require.NoError(t, os.WriteFile(full, []byte(content), 0o644))
	return full
}

func descriptorNames(set *descriptorpb.FileDescriptorSet) []string {
	names := make([]string, 0, len(set.GetFile()))
	for _, f := range set.GetFile() {
		names = append(names, f.GetName())
	}
	return names
}

func writeShopFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeTestFile(t, root, "protobuf.mod", "module github.com/acme/shop\nroots proto\n")
	writeTestFile(t, root, "proto/common/v1/money.proto", `syntax = "proto3";
package acme.common.v1;
// Money represents a currency amount.
message Money { string currency = 1; int64 units = 2; }
`)
	writeTestFile(t, root, "proto/orders/v1/order.proto", `syntax = "proto3";
package acme.orders.v1;
import "common/v1/money.proto";
import "google/protobuf/timestamp.proto";
// Order is a purchase.
message Order {
  string id = 1;
  acme.common.v1.Money total = 2;
  google.protobuf.Timestamp created_at = 3;
}
`)
	writeTestFile(t, root, "proto/users/v1/user.proto", `syntax = "proto3";
package acme.users.v1;
message User { string id = 1; }
`)
	return root
}

func TestBuildModuleDiscoveryAndPlainDir(t *testing.T) {
	t.Parallel()

	t.Run("upward_protobuf_mod_discovery_from_nested_dir", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(root, ".git"), 0o755))
		writeTestFile(t, root, "protobuf.mod", "module github.com/acme/contracts\nroots proto\n")
		writeTestFile(t, root, "proto/acme/v1/user.proto", `syntax = "proto3";
package acme.v1;
import "google/protobuf/timestamp.proto";
// User represents an account.
message User {
  string id = 1;
  google.protobuf.Timestamp created_at = 2;
}
`)
		nested := filepath.Join(root, "proto", "acme", "v1")
		res, err := build.Build(t.Context(), logger.NewNop(), nil, build.Request{WorkDir: nested})
		require.NoError(t, err)
		assert.Equal(t, root, res.ModuleDir)
		assert.Equal(t, "github.com/acme/contracts", res.ModuleName)
		assert.Equal(t, []string{"acme/v1/user.proto"}, res.Targets)
		assert.Equal(t, []string{"google/protobuf/timestamp.proto", "acme/v1/user.proto"}, descriptorNames(res.DescriptorSet))
		assert.NotNil(t, res.DescriptorSet.GetFile()[1].GetSourceCodeInfo())
	})

	t.Run("explicit_dir_does_not_climb_to_parent_manifest", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(root, ".git"), 0o755))
		writeTestFile(t, root, "protobuf.mod", "module github.com/acme/root\nroots proto\n")
		writeTestFile(t, root, "proto/root.proto", "syntax = \"proto3\";\npackage acme.root;\nmessage Root {}\n")
		writeTestFile(t, root, "standalone/only.proto", "syntax = \"proto3\";\npackage standalone;\nmessage Only {}\n")

		res, err := build.Build(t.Context(), logger.NewNop(), nil, build.Request{
			WorkDir: root,
			Dir:     "standalone",
		})
		require.NoError(t, err)
		assert.Equal(t, filepath.Join(root, "standalone"), res.ModuleDir)
		assert.Empty(t, res.ModuleName)
		assert.Equal(t, []string{"only.proto"}, res.Targets)
		assert.Equal(t, []string{"only.proto"}, descriptorNames(res.DescriptorSet))
	})

	t.Run("plain_directory_without_manifest_compiles", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeTestFile(t, dir, "api/echo.proto", "syntax = \"proto3\";\npackage api;\nmessage Echo { string msg = 1; }\n")

		res, err := build.Build(t.Context(), logger.NewNop(), nil, build.Request{WorkDir: dir})
		require.NoError(t, err)
		assert.Equal(t, []string{"api/echo.proto"}, res.Targets)
		assert.Equal(t, []string{"api/echo.proto"}, descriptorNames(res.DescriptorSet))
	})

	t.Run("legacy_v0_config_is_rejected", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeTestFile(t, dir, "easyp.yaml", "lint:\n  use:\n    - MINIMAL\n")
		writeTestFile(t, dir, "api.proto", "syntax = \"proto3\";\npackage api;\nmessage A {}\n")

		_, err := build.Build(t.Context(), logger.NewNop(), nil, build.Request{WorkDir: dir})
		require.ErrorIs(t, err, v1.ErrLegacyConfiguration)
	})

	t.Run("empty_directory_returns_err_empty_input_files", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeTestFile(t, dir, "protobuf.mod", "module github.com/acme/empty\n")

		_, err := build.Build(t.Context(), logger.NewNop(), nil, build.Request{WorkDir: dir})
		require.ErrorIs(t, err, core.ErrEmptyInputFiles)
	})

	t.Run("canceled_context", func(t *testing.T) {
		t.Parallel()
		dir := writeShopFixture(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		_, err := build.Build(ctx, logger.NewNop(), nil, build.Request{WorkDir: dir})
		require.ErrorIs(t, err, context.Canceled)
	})

	t.Run("escaping_symlink_in_module_is_rejected", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS == "windows" {
			t.Skip("symlink permissions vary on Windows")
		}
		parent := t.TempDir()
		secret := writeTestFile(t, parent, "outside/secret.proto", "syntax = \"proto3\";\npackage secret;\nmessage Secret {}\n")

		root := filepath.Join(parent, "mod")
		writeTestFile(t, root, "protobuf.mod", "module github.com/acme/link\nroots proto\n")
		protoDir := filepath.Join(root, "proto")
		require.NoError(t, os.MkdirAll(protoDir, 0o755))
		relTarget, err := filepath.Rel(protoDir, secret)
		require.NoError(t, err)
		require.NoError(t, os.Symlink(relTarget, filepath.Join(protoDir, "escape.proto")))

		_, err = build.Build(t.Context(), logger.NewNop(), nil, build.Request{WorkDir: root})
		require.ErrorIs(t, err, sourceview.ErrOutsideRoot)
	})
}

func TestBuildImportsSourceInfoAndFilters(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name              string
		req               build.Request
		wantTargets       []string
		wantFiles         []string
		wantSourceInfoNil bool
		wantErrContains   string
	}{
		{
			name:        "default_includes_all_files_and_imports",
			req:         build.Request{},
			wantTargets: []string{"common/v1/money.proto", "orders/v1/order.proto", "users/v1/user.proto"},
			wantFiles:   []string{"common/v1/money.proto", "google/protobuf/timestamp.proto", "orders/v1/order.proto", "users/v1/user.proto"},
		},
		{
			name:        "exclude_imports_strips_wkt_and_unselected_imports",
			req:         build.Request{Paths: []string{"proto/orders/v1"}, ExcludeImports: true},
			wantTargets: []string{"orders/v1/order.proto"},
			wantFiles:   []string{"orders/v1/order.proto"},
		},
		{
			name:        "path_filter_includes_transitive_imports_by_default",
			req:         build.Request{Paths: []string{"proto/orders/v1"}},
			wantTargets: []string{"orders/v1/order.proto"},
			wantFiles:   []string{"common/v1/money.proto", "google/protobuf/timestamp.proto", "orders/v1/order.proto"},
		},
		{
			name:        "package_filter_selects_exact_package",
			req:         build.Request{Packages: []string{"acme.users.v1"}},
			wantTargets: []string{"users/v1/user.proto"},
			wantFiles:   []string{"users/v1/user.proto"},
		},
		{
			name:        "path_and_package_intersection_succeeds",
			req:         build.Request{Paths: []string{"proto"}, Packages: []string{"acme.orders.v1"}, ExcludeImports: true},
			wantTargets: []string{"orders/v1/order.proto"},
			wantFiles:   []string{"orders/v1/order.proto"},
		},
		{
			name:            "path_and_package_intersection_unmatched_path_fails",
			req:             build.Request{Paths: []string{"proto/orders/v1", "proto/users/v1"}, Packages: []string{"acme.orders.v1"}, ExcludeImports: true},
			wantErrContains: "--path did not match any module source files: proto/users/v1",
		},
		{
			name:              "exclude_source_info_omits_locations",
			req:               build.Request{Packages: []string{"acme.users.v1"}, ExcludeSourceInfo: true},
			wantTargets:       []string{"users/v1/user.proto"},
			wantFiles:         []string{"users/v1/user.proto"},
			wantSourceInfoNil: true,
		},
		{
			name:            "unmatched_path_fails",
			req:             build.Request{Paths: []string{"proto/missing"}},
			wantErrContains: "--path did not match any module source files: proto/missing",
		},
		{
			name:            "unmatched_package_fails",
			req:             build.Request{Packages: []string{"acme.unknown.v1"}},
			wantErrContains: "--package did not match any module source files: acme.unknown.v1",
		},
		{
			name:            "invalid_path_selector_fails",
			req:             build.Request{Paths: []string{"../escape"}},
			wantErrContains: "ValidatePathSelectors",
		},
		{
			name:            "invalid_package_selector_fails",
			req:             build.Request{Packages: []string{"bad package!"}},
			wantErrContains: "ValidatePackageSelectors",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			req := tt.req
			req.WorkDir = writeShopFixture(t)

			res, err := build.Build(t.Context(), logger.NewNop(), nil, req)
			if tt.wantErrContains != "" {
				require.ErrorContains(t, err, tt.wantErrContains)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantTargets, res.Targets)
			assert.Equal(t, tt.wantFiles, descriptorNames(res.DescriptorSet))
			for _, f := range res.DescriptorSet.GetFile() {
				if tt.wantSourceInfoNil {
					assert.Nil(t, f.GetSourceCodeInfo())
				} else {
					assert.NotNil(t, f.GetSourceCodeInfo())
				}
			}
		})
	}
}

func TestBuildDependenciesReplaceAndFrozen(t *testing.T) {
	t.Parallel()

	t.Run("locked_dependency_and_frozen_succeed", func(t *testing.T) {
		t.Parallel()
		depDir := t.TempDir()
		writeTestFile(t, depDir, "protobuf.mod", "module github.com/acme/shared\nroots api\n")
		writeTestFile(t, depDir, "api/shared/v1/id.proto", "syntax = \"proto3\";\npackage shared.v1;\nmessage ID { string value = 1; }\n")

		root := t.TempDir()
		writeTestFile(t, root, "protobuf.mod", "module github.com/acme/app\nroots proto\nrequire github.com/acme/shared v1.0.0\n")
		writeTestFile(t, root, "protobuf.lock", "version: v1\nmodules:\n  - source: github.com/acme/shared\n    version: v1.0.0\n    commit: "+testCommitA+"\n    hash: "+testHashA+"\n")
		writeTestFile(t, root, "proto/app/v1/app.proto", `syntax = "proto3";
package app.v1;
import "shared/v1/id.proto";
message App { shared.v1.ID id = 1; }
`)

		cache := &fakeCache{
			installed: map[string]struct {
				dir    string
				module v1.Module
			}{
				"github.com/acme/shared": {
					dir:    depDir,
					module: v1.Module{Name: "github.com/acme/shared", Roots: []string{"api"}},
				},
			},
		}

		res, err := build.Build(t.Context(), logger.NewNop(), cache, build.Request{WorkDir: root, Frozen: true})
		require.NoError(t, err)
		assert.Equal(t, []string{"shared/v1/id.proto", "app/v1/app.proto"}, descriptorNames(res.DescriptorSet))

		excluded, err := build.Build(t.Context(), logger.NewNop(), cache, build.Request{WorkDir: root, Frozen: true, ExcludeImports: true})
		require.NoError(t, err)
		assert.Equal(t, []string{"app/v1/app.proto"}, descriptorNames(excluded.DescriptorSet))
	})

	t.Run("local_replace_works_normally_and_fails_in_frozen", func(t *testing.T) {
		t.Parallel()
		parent := t.TempDir()
		depDir := filepath.Join(parent, "local-dep")
		writeTestFile(t, depDir, "protobuf.mod", "module github.com/acme/localdep\nroots proto\n")
		writeTestFile(t, depDir, "proto/localdep/v1/item.proto", "syntax = \"proto3\";\npackage localdep.v1;\nmessage Item { string sku = 1; }\n")

		appDir := filepath.Join(parent, "app")
		writeTestFile(t, appDir, "protobuf.mod", "module github.com/acme/app\nroots proto\nrequire github.com/acme/localdep\nreplace github.com/acme/localdep => ../local-dep\n")
		writeTestFile(t, appDir, "proto/app/v1/cart.proto", `syntax = "proto3";
package app.v1;
import "localdep/v1/item.proto";
message Cart { repeated localdep.v1.Item items = 1; }
`)

		res, err := build.Build(t.Context(), logger.NewNop(), &fakeCache{}, build.Request{WorkDir: appDir})
		require.NoError(t, err)
		assert.Equal(t, []string{"localdep/v1/item.proto", "app/v1/cart.proto"}, descriptorNames(res.DescriptorSet))

		_, err = build.Build(t.Context(), logger.NewNop(), &fakeCache{}, build.Request{WorkDir: appDir, Frozen: true})
		require.ErrorContains(t, err, "replace")
	})

	t.Run("frozen_rejects_missing_lock_and_plain_dir", func(t *testing.T) {
		t.Parallel()
		modDir := t.TempDir()
		writeTestFile(t, modDir, "protobuf.mod", "module github.com/acme/nolock\n")
		writeTestFile(t, modDir, "a.proto", "syntax = \"proto3\";\npackage a;\nmessage A {}\n")

		_, err := build.Build(t.Context(), logger.NewNop(), nil, build.Request{WorkDir: modDir, Frozen: true})
		require.ErrorContains(t, err, "protobuf.lock")

		plainDir := t.TempDir()
		writeTestFile(t, plainDir, "a.proto", "syntax = \"proto3\";\npackage a;\nmessage A {}\n")
		_, err = build.Build(t.Context(), logger.NewNop(), nil, build.Request{WorkDir: plainDir, Frozen: true})
		require.ErrorContains(t, err, "protobuf.mod")
	})

	t.Run("import_collision_between_roots_fails", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeTestFile(t, root, "protobuf.mod", "module github.com/acme/dup\nroots a b\n")
		writeTestFile(t, root, "a/same.proto", "syntax = \"proto3\";\npackage dup;\nmessage A {}\n")
		writeTestFile(t, root, "b/same.proto", "syntax = \"proto3\";\npackage dup;\nmessage B {}\n")

		_, err := build.Build(t.Context(), logger.NewNop(), nil, build.Request{WorkDir: root})
		require.ErrorContains(t, err, "duplicate import path")
	})

	t.Run("import_collision_detected_even_when_package_excludes_colliding_file", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeTestFile(t, root, "protobuf.mod", "module github.com/acme/dup\nroots a b\n")
		writeTestFile(t, root, "a/keep.proto", "syntax = \"proto3\";\npackage keep;\nmessage Keep {}\n")
		writeTestFile(t, root, "a/same.proto", "syntax = \"proto3\";\npackage dup;\nmessage A {}\n")
		writeTestFile(t, root, "b/same.proto", "syntax = \"proto3\";\npackage dup;\nmessage B {}\n")

		_, err := build.Build(t.Context(), logger.NewNop(), nil, build.Request{
			WorkDir:  root,
			Packages: []string{"keep"},
		})
		require.ErrorContains(t, err, "duplicate import path")
	})

	t.Run("import_collision_between_own_root_and_dependency_fails", func(t *testing.T) {
		t.Parallel()
		parent := t.TempDir()
		depDir := filepath.Join(parent, "dep")
		writeTestFile(t, depDir, "protobuf.mod", "module github.com/acme/dep\nroots proto\n")
		writeTestFile(t, depDir, "proto/shared/v1/same.proto", "syntax = \"proto3\";\npackage shared.v1;\nmessage Dep {}\n")

		appDir := filepath.Join(parent, "app")
		writeTestFile(t, appDir, "protobuf.mod", "module github.com/acme/app\nroots proto\nrequire github.com/acme/dep\nreplace github.com/acme/dep => ../dep\n")
		writeTestFile(t, appDir, "proto/shared/v1/same.proto", "syntax = \"proto3\";\npackage shared.v1;\nmessage Own {}\n")

		_, err := build.Build(t.Context(), logger.NewNop(), &fakeCache{}, build.Request{WorkDir: appDir})
		require.ErrorContains(t, err, "duplicate import path")
	})

	t.Run("compile_error_is_surfaced", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeTestFile(t, root, "broken.proto", "syntax = \"proto3\";\npackage broken;\nmessage Broken { UnknownType x = 1; }\n")

		_, err := build.Build(t.Context(), logger.NewNop(), nil, build.Request{WorkDir: root})
		require.ErrorContains(t, err, "UnknownType")
	})
}
