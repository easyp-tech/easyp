package gitmodules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/easyp-tech/easyp/internal/adapters/bsr"
	v1 "github.com/easyp-tech/easyp/internal/config/v1"
	"github.com/easyp-tech/easyp/internal/modules"
)

// TestTidyBufV2SelfDepAndUnresolvedBSR mirrors real-world Buf v2 workspaces
// (such as cludden/protoc-gen-go-temporal + temporalio/api) that declare:
//   - a published named module alongside unnamed examples/tests,
//   - a BSR self-dependency on that named module,
//   - an unused unmapped BSR dependency (e.g. buf.build/alta/protopatch), and
//   - an unmapped BSR dependency already provided directly via protobuf.mod.
func TestTidyBufV2SelfDepAndUnresolvedBSR(t *testing.T) {
	t.Parallel()

	apiRepo := createLocalGitRepo(t, map[string]string{
		"buf.yaml": "version: v1\nname: buf.build/acme/api\ndeps:\n  - buf.build/acme/unused-annotations\n",
		"acme/api/v1/common.proto": `syntax = "proto3";
package acme.api.v1;
message Payload { string data = 1; }
`,
		"acme/api/v1/annotated.proto": `syntax = "proto3";
package acme.api.v1;
import "unused/v1/annotations.proto";
message Annotated { string data = 1; }
`,
	}, "v1.0.0")

	pluginRepo := createLocalGitRepo(t, map[string]string{
		"buf.yaml": `version: v2
modules:
  - path: examples/example/proto
  - path: proto
    name: buf.build/acme/plugin
  - path: test/patch/proto
deps:
  - buf.build/acme/protopatch
  - buf.build/acme/plugin
  - buf.build/acme/api
`,
		"buf.lock": `version: v2
deps:
  - name: buf.build/acme/protopatch
    commit: ` + strings.Repeat("a", 32) + `
  - name: buf.build/acme/plugin
    commit: ` + strings.Repeat("b", 32) + `
  - name: buf.build/acme/api
    commit: ` + strings.Repeat("c", 32) + `
`,
		"proto/plugin/v1/plugin.proto": `syntax = "proto3";
package plugin.v1;
import "acme/api/v1/common.proto";
message Options { acme.api.v1.Payload payload = 1; }
`,
		// Unnamed example colliding with consumer's own example/v1/example.proto if wrongly exported.
		"examples/example/proto/example/v1/example.proto": `syntax = "proto3";
package example.v1;
message ExampleCollision {}
`,
		"test/patch/proto/test/patch.proto": `syntax = "proto3";
package test.patch;
import "patch/go.proto";
message PatchTest {}
`,
	}, "v1.0.0")

	t.Run("unused unmapped BSR and consumer-provided Git dep succeed and replay frozen", func(t *testing.T) {
		t.Parallel()
		consumer := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(consumer, "example/v1"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(consumer, v1.ModuleFile), []byte(
			"module example.com/app\n\nrequire (\n\t"+pluginRepo+" v1.0.0\n\t"+apiRepo+" v1.0.0\n)\n",
		), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(consumer, "example/v1/example.proto"), []byte(`syntax = "proto3";
package example.v1;
import "plugin/v1/plugin.proto";
message Hello { plugin.v1.Options opts = 1; }
`), 0o600))

		cache := NewWithBSRResolver(t.TempDir(), bsr.StaticResolver{})
		_, err := modules.TidyWithReport(t.Context(), consumer, cache)
		require.NoError(t, err)

		lock, err := modules.ReadLock(filepath.Join(consumer, v1.LockFile))
		require.NoError(t, err)
		require.Len(t, lock.Modules, 2)

		var pluginEntry v1.LockedModule
		for _, entry := range lock.Modules {
			if entry.Source == pluginRepo {
				pluginEntry = entry
			}
		}
		require.Equal(t, pluginRepo, pluginEntry.Source)
		// Self-dep buf.build/acme/plugin must be filtered out; the 2 external unmapped deps are unresolved.
		require.Len(t, pluginEntry.BSR, 2)
		for _, binding := range pluginEntry.BSR {
			assert.NotEqual(t, "buf.build/acme/plugin", binding.Dependency.Module)
			assert.Equal(t, v1.BSRUnresolved, binding.Resolution)
			assert.Equal(t, v1.Requirement{}, binding.Git)
		}

		// Frozen replay must succeed cleanly on a fresh cache without calling the BSR resolver.
		freshCache := NewWithBSRResolver(t.TempDir(), nil)
		roots, err := modules.EnsureFrozenSources(t.Context(), consumer, freshCache)
		require.NoError(t, err)
		own, err := modules.ModuleSources(consumer, v1.Module{Name: "example.com/app", Roots: []string{"."}})
		require.NoError(t, err)
		require.NoError(t, modules.CheckSourceCollisions(append(own, roots...)))
	})

	t.Run("missing import backed by unresolved BSR dep reports actionable hint", func(t *testing.T) {
		t.Parallel()
		consumer := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(consumer, v1.ModuleFile), []byte(
			"module example.com/app\n\nrequire (\n\t"+pluginRepo+" v1.0.0\n)\n",
		), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(consumer, "app.proto"), []byte(`syntax = "proto3";
package app.v1;
import "plugin/v1/plugin.proto";
message Hello { plugin.v1.Options opts = 1; }
`), 0o600))

		cache := NewWithBSRResolver(t.TempDir(), bsr.StaticResolver{})
		_, err := modules.TidyWithReport(t.Context(), consumer, cache)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "acme/api/v1/common.proto")
		assert.Contains(t, err.Error(), "unmapped BSR dependencies were skipped")
		assert.Contains(t, err.Error(), "buf.build/acme/api")
		assert.Contains(t, err.Error(), "protobuf.mod")
	})
}

func createLocalGitRepo(t *testing.T, files map[string]string, tag string) string {
	t.Helper()
	remote := t.TempDir()
	for name, content := range files {
		full := filepath.Join(remote, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o600))
	}
	runTestGit(t, remote, "init", "-q")
	runTestGit(t, remote, "add", ".")
	runTestGit(t, remote, "-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "-qm", "initial")
	if tag != "" {
		runTestGit(t, remote, "tag", tag)
	}
	return remote
}
