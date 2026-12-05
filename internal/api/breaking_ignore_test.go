package api

import (
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v2"

	"github.com/easyp-tech/easyp/internal/logger"
)

func TestBreakingIgnoreMatcherIsPolicyRelativeAndSupportsGlobs(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	matcher, err := breakingIgnoreMatcher(root, filepath.Join(root, "api"), []string{"generated", "legacy/old.proto", "**/*_internal.proto", "v1/*.proto"})
	require.NoError(t, err)
	require.NotNil(t, matcher)

	assert.True(t, matcher("api/generated/item.proto"))
	assert.True(t, matcher("api/generated/deep/item.proto"))
	assert.False(t, matcher("api/generated_other/item.proto"))
	assert.True(t, matcher("api/legacy/old.proto"))
	assert.False(t, matcher("api/legacy/new.proto"))
	assert.True(t, matcher("api/sub/foo_internal.proto"))
	assert.True(t, matcher("api/foo_internal.proto"))
	assert.True(t, matcher("api/v1/direct.proto"))
	assert.False(t, matcher("api/v1/nested/deep.proto"))
	assert.False(t, matcher("other/generated/item.proto"))
	assert.False(t, matcher("other/foo_internal.proto"))

	for _, bad := range []string{"", "   ", "../other", root, "api/[bad.proto", "api/***/*.proto"} {
		_, err := breakingIgnoreMatcher(root, filepath.Join(root, "api"), []string{bad})
		require.Error(t, err, bad)
	}
	outside := t.TempDir()
	_, err = breakingIgnoreMatcher(root, outside, []string{"generated"})
	require.ErrorContains(t, err, "leaves the repository")
}

func TestBreakingV1BareBaselineAndIgnoreGlobsEndToEnd(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "easyp.yaml")
	writeV1GenerateFixture(t, root, "easyp.yaml", "version: v1\nbreaking:\n  baseline: baseline\n  ignore:\n    - '**/*_internal.proto'\n")
	writeV1GenerateFixture(t, root, "nested/types_internal.proto", "syntax = \"proto3\";\npackage nested.v1;\nmessage Internal {\n  string id = 1;\n}\n")
	writeV1GenerateFixture(t, root, "nested/admin_internal.proto", "syntax = \"proto3\";\npackage nested.v1;\nmessage Admin {\n  string id = 1;\n  string secret = 2;\n}\n")
	writeV1GenerateFixture(t, root, "nested/drop_internal.proto", "syntax = \"proto3\";\npackage nested.v1;\nmessage DropMe {\n  string x = 1;\n}\n")
	writeV1GenerateFixture(t, root, "nested/public.proto", "syntax = \"proto3\";\npackage nested.v1;\nimport \"nested/types_internal.proto\";\nmessage Public {\n  string id = 1;\n  Internal details = 2;\n}\n")

	runTestGit(t, root, "init", "-q")
	runTestGit(t, root, "add", ".")
	runTestGit(t, root, "-c", "user.name=EasyP test", "-c", "user.email=test@example.test", "commit", "-qm", "baseline")
	runTestGit(t, root, "branch", "baseline")

	// Break a standalone ignored file and delete another ignored file; public.proto remains compatible and still imports types_internal.proto.
	writeV1GenerateFixture(t, root, "nested/admin_internal.proto", "syntax = \"proto3\";\npackage nested.v1;\nmessage Admin {\n  string id = 1;\n}\n")
	require.NoError(t, os.Remove(filepath.Join(root, "nested/drop_internal.proto")))

	set := flag.NewFlagSet("test", flag.ContinueOnError)
	set.String(flagLintDirectoryPath.Name, ".", "")
	ctx := cli.NewContext(&cli.App{}, set, nil)
	ctx.Context = t.Context()

	issues, err := (BreakingCheck{}).checkV1Policies(ctx, logger.NewNop(), configPath, root, root)
	require.NoError(t, err)
	assert.Empty(t, issues)

	// Breaking a non-ignored file still reports a finding.
	writeV1GenerateFixture(t, root, "nested/public.proto", "syntax = \"proto3\";\npackage nested.v1;\nimport \"nested/types_internal.proto\";\nmessage Public {\n  Internal details = 2;\n}\n")
	issues, err = (BreakingCheck{}).checkV1Policies(ctx, logger.NewNop(), configPath, root, root)
	require.NoError(t, err)
	require.NotEmpty(t, issues)
	assert.Equal(t, "nested/public.proto", issues[0].Path)
}
