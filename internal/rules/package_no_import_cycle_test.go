package rules_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/easyp-tech/easyp/internal/core"
	"github.com/easyp-tech/easyp/internal/protoast"
	"github.com/easyp-tech/easyp/internal/rules"
)

func parseRuleProtoInfo(t *testing.T, path, src string, imported map[core.ImportPath]*protoast.File) core.ProtoInfo {
	t.Helper()
	file, err := protoast.Parse(path, []byte(src))
	require.NoError(t, err)
	return core.ProtoInfo{
		Path:          path,
		File:          file,
		ImportedFiles: imported,
	}
}

func TestPackageNoImportCycle_Message(t *testing.T) {
	t.Parallel()
	rule := &rules.PackageNoImportCycle{}
	assert.Equal(t, "package import cycle", rule.Message())
}

func TestPackageNoImportCycle_DetectsCyclesAndIgnoresAcyclic(t *testing.T) {
	t.Parallel()

	t.Run("two_package_cycle", func(t *testing.T) {
		t.Parallel()
		fileA, err := protoast.Parse("a/a.proto", []byte(`syntax = "proto3"; package a; import "b/b.proto"; message A {}`))
		require.NoError(t, err)
		fileB, err := protoast.Parse("b/b.proto", []byte(`syntax = "proto3"; package b; import "a/a.proto"; message B {}`))
		require.NoError(t, err)

		rule := &rules.PackageNoImportCycle{}
		require.NoError(t, rule.Collect(core.ProtoInfo{Path: "a/a.proto", File: fileA, ImportedFiles: map[core.ImportPath]*protoast.File{"b/b.proto": fileB}}))
		require.NoError(t, rule.Collect(core.ProtoInfo{Path: "b/b.proto", File: fileB, ImportedFiles: map[core.ImportPath]*protoast.File{"a/a.proto": fileA}}))

		issues := rule.Finish()
		require.Len(t, issues, 2)
		assert.Equal(t, "a/a.proto", issues[0].Path)
		assert.Equal(t, "PACKAGE_NO_IMPORT_CYCLE", issues[0].RuleName)
		assert.Equal(t, "a -> b -> a", issues[0].SourceName)
		assert.Equal(t, "b/b.proto", issues[1].Path)
		assert.Equal(t, "b -> a -> b", issues[1].SourceName)
	})

	t.Run("three_package_cycle", func(t *testing.T) {
		t.Parallel()
		fileA, err := protoast.Parse("a/a.proto", []byte(`syntax = "proto3"; package a; import "b/b.proto";`))
		require.NoError(t, err)
		fileB, err := protoast.Parse("b/b.proto", []byte(`syntax = "proto3"; package b; import "c/c.proto";`))
		require.NoError(t, err)
		fileC, err := protoast.Parse("c/c.proto", []byte(`syntax = "proto3"; package c; import "a/a.proto";`))
		require.NoError(t, err)

		rule := &rules.PackageNoImportCycle{}
		require.NoError(t, rule.Collect(core.ProtoInfo{Path: "a/a.proto", File: fileA, ImportedFiles: map[core.ImportPath]*protoast.File{"b/b.proto": fileB}}))
		require.NoError(t, rule.Collect(core.ProtoInfo{Path: "b/b.proto", File: fileB, ImportedFiles: map[core.ImportPath]*protoast.File{"c/c.proto": fileC}}))
		require.NoError(t, rule.Collect(core.ProtoInfo{Path: "c/c.proto", File: fileC, ImportedFiles: map[core.ImportPath]*protoast.File{"a/a.proto": fileA}}))

		issues := rule.Finish()
		require.Len(t, issues, 3)
		assert.Equal(t, "a -> b -> c -> a", issues[0].SourceName)
		assert.Equal(t, "b -> c -> a -> b", issues[1].SourceName)
		assert.Equal(t, "c -> a -> b -> c", issues[2].SourceName)
	})

	t.Run("acyclic_and_same_package_allowed", func(t *testing.T) {
		t.Parallel()
		fileA1, err := protoast.Parse("a/one.proto", []byte(`syntax = "proto3"; package a; import "a/two.proto"; import "b/b.proto";`))
		require.NoError(t, err)
		fileA2, err := protoast.Parse("a/two.proto", []byte(`syntax = "proto3"; package a; import "a/one.proto";`))
		require.NoError(t, err)
		fileB, err := protoast.Parse("b/b.proto", []byte(`syntax = "proto3"; package b; import "c/c.proto";`))
		require.NoError(t, err)
		fileC, err := protoast.Parse("c/c.proto", []byte(`syntax = "proto3"; package c;`))
		require.NoError(t, err)

		rule := &rules.PackageNoImportCycle{}
		require.NoError(t, rule.Collect(core.ProtoInfo{Path: "a/one.proto", File: fileA1, ImportedFiles: map[core.ImportPath]*protoast.File{"a/two.proto": fileA2, "b/b.proto": fileB}}))
		require.NoError(t, rule.Collect(core.ProtoInfo{Path: "a/two.proto", File: fileA2, ImportedFiles: map[core.ImportPath]*protoast.File{"a/one.proto": fileA1}}))
		require.NoError(t, rule.Collect(core.ProtoInfo{Path: "b/b.proto", File: fileB, ImportedFiles: map[core.ImportPath]*protoast.File{"c/c.proto": fileC}}))
		require.NoError(t, rule.Collect(core.ProtoInfo{Path: "c/c.proto", File: fileC}))

		assert.Empty(t, rule.Finish())
	})
}

func TestPackageNoImportCycle_DeepDiamondDAGCompletesQuickly(t *testing.T) {
	t.Parallel()

	// 40-layer diamond DAG has 2^40 simple paths from layer 0 to layer 40.
	// Without memoizing visited dead-end nodes, DFS hangs exponentially.
	const layers = 40
	files := make(map[string]*protoast.File, layers*2+1)

	nodeName := func(layer, side int) (string, string) {
		pkg := fmt.Sprintf("dag.l%02d.s%d", layer, side)
		path := fmt.Sprintf("dag/l%02d/s%d.proto", layer, side)
		return pkg, path
	}

	sinkPkg, sinkPath := fmt.Sprintf("dag.l%02d", layers), fmt.Sprintf("dag/l%02d/sink.proto", layers)
	sinkFile, err := protoast.Parse(sinkPath, []byte(fmt.Sprintf("syntax = \"proto3\"; package %s;\n", sinkPkg)))
	require.NoError(t, err)
	files[sinkPath] = sinkFile

	for layer := layers - 1; layer >= 0; layer-- {
		for side := range 2 {
			pkg, path := nodeName(layer, side)
			var b strings.Builder
			fmt.Fprintf(&b, "syntax = \"proto3\";\npackage %s;\n", pkg)
			if layer == layers-1 {
				fmt.Fprintf(&b, "import %q;\n", sinkPath)
			} else {
				_, leftPath := nodeName(layer+1, 0)
				_, rightPath := nodeName(layer+1, 1)
				fmt.Fprintf(&b, "import %q;\nimport %q;\n", leftPath, rightPath)
			}
			parsed, err := protoast.Parse(path, []byte(b.String()))
			require.NoError(t, err)
			files[path] = parsed
		}
	}

	rule := &rules.PackageNoImportCycle{}
	for path, file := range files {
		imported := make(map[core.ImportPath]*protoast.File, len(file.Imports))
		for _, imp := range file.Imports {
			imported[core.ImportPath(imp.Location)] = files[imp.Location]
		}
		require.NoError(t, rule.Collect(core.ProtoInfo{Path: path, File: file, ImportedFiles: imported}))
	}

	started := time.Now()
	issues := rule.Finish()
	assert.Empty(t, issues)
	assert.Less(t, time.Since(started), time.Second)
}
