package compilerbackend

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/easyp-tech/easyprotoc/protoc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/types/descriptorpb"
)

func TestCompileUsesAuthorizedVirtualSourcesAndTargetOrder(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	sources := map[string]string{
		filepath.Join(root, "shared.proto"): `syntax="proto3"; package shared; message Value { string text=1; }`,
		filepath.Join(root, "a.proto"):      `syntax="proto3"; package a; import "shared.proto"; message A { shared.Value value=1; }`,
		filepath.Join(root, "b.proto"):      `syntax="proto3"; package b; message B { string value=1; }`,
	}
	accessor := func(name string) (io.ReadCloser, error) {
		text, ok := sources[name]
		if !ok {
			return nil, fs.ErrNotExist
		}
		return io.NopCloser(strings.NewReader(text)), nil
	}
	set, err := CompileDescriptorSet(t.Context(), Request{
		Files: []string{"b.proto", "a.proto", "b.proto"}, ImportPaths: []string{root},
		Accessor: accessor, StandardImports: true, SourceInfo: true,
	})
	require.NoError(t, err)
	require.Len(t, set.Files, 3)
	assert.Equal(t, "b.proto", set.Files[0].GetName())
	assert.Equal(t, "shared.proto", set.Files[1].GetName())
	assert.Equal(t, "a.proto", set.Files[2].GetName())
	assert.Equal(t, []string{"shared.proto"}, set.Dependencies)
	assert.Equal(t, []string{"shared.proto"}, set.Files[2].GetDependency())
	assert.Equal(t, ".shared.Value", set.Files[2].MessageType[0].Field[0].GetTypeName())
}

func TestCompilePreservesResolverFailure(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		err  error
		want error
	}{
		{name: "permission", err: fs.ErrPermission, want: fs.ErrPermission},
		{name: "missing", err: fs.ErrNotExist, want: protoc.ErrFileNotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			set, err := CompileDescriptorSet(t.Context(), Request{Files: []string{"entry.proto"}, Accessor: func(name string) (io.ReadCloser, error) {
				if name == "entry.proto" {
					return io.NopCloser(strings.NewReader("syntax=\"proto3\";\n\n\nimport \"denied.proto\";\nmessage Entry {}")), nil
				}
				return nil, tt.err
			}})
			require.ErrorIs(t, err, tt.want)
			assert.Empty(t, set.Files)
			assert.Contains(t, err.Error(), "denied.proto")
		})
	}
}

func TestDescriptorCompileRespectsRootOrderAndTerminalErrors(t *testing.T) {
	t.Parallel()
	denied := errors.New("source denied")
	var opened []string
	_, err := CompileDescriptorSet(t.Context(), Request{
		Files: []string{"google/protobuf/empty.proto"}, ImportPaths: []string{"first", "second"}, StandardImports: true,
		Accessor: func(name string) (io.ReadCloser, error) {
			opened = append(opened, name)
			return nil, denied
		},
	})
	require.ErrorIs(t, err, denied)
	assert.Equal(t, []string{filepath.Join("first", "google/protobuf/empty.proto")}, opened)
}

func TestCompileReportsSourceLocationsAndSyntaxErrors(t *testing.T) {
	t.Parallel()
	resolve := func(string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("syntax=\"proto3\";\npackage api;\nmessage Item {\n  string value=1;\n}\n")), nil
	}
	set, err := CompileDescriptorSet(t.Context(), Request{Files: []string{"api.proto"}, Accessor: resolve, SourceInfo: true})
	require.NoError(t, err)
	registry, err := protodesc.NewFiles(&descriptorpb.FileDescriptorSet{File: set.Files})
	require.NoError(t, err)
	file, err := registry.FindFileByPath("api.proto")
	require.NoError(t, err)
	field := file.Messages().Get(0).Fields().Get(0)
	location := file.SourceLocations().ByDescriptor(field)
	assert.Equal(t, 3, location.StartLine)
	assert.Equal(t, 2, location.StartColumn)
	_, err = CompileDescriptorSet(t.Context(), Request{Files: []string{"bad.proto"}, Accessor: func(string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("syntax=\"proto3\";\nmessage Item {\n  Missing value=1;\n}\n")), nil
	}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "bad.proto:3:3")
}

func TestCompileCanceledDoesNotOpenSources(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := CompileDescriptorSet(ctx, Request{Files: []string{"input.proto"}, Accessor: func(string) (io.ReadCloser, error) {
		t.Error("canceled compilation opened a source")
		return nil, fs.ErrNotExist
	}})
	require.ErrorIs(t, err, context.Canceled)
}

type failingSource struct {
	readErr  error
	closeErr error
	closed   bool
}

func (s *failingSource) Read([]byte) (int, error) { return 0, s.readErr }
func (s *failingSource) Close() error {
	s.closed = true
	return s.closeErr
}

func TestCompileClosesSourcesAndPreservesBothErrors(t *testing.T) {
	t.Parallel()
	readErr := errors.New("read failed")
	closeErr := errors.New("close failed")
	source := &failingSource{readErr: readErr, closeErr: closeErr}
	set, err := CompileDescriptorSet(t.Context(), Request{Files: []string{"input.proto"}, Accessor: func(string) (io.ReadCloser, error) { return source, nil }})
	require.ErrorIs(t, err, readErr)
	require.ErrorIs(t, err, closeErr)
	assert.True(t, source.closed)
	assert.Empty(t, set.Files)
}

func TestCompileDescriptorSetProto2GroupsDefaultsAndAnyOption(t *testing.T) {
	t.Parallel()

	const src = `syntax = "proto2";
package p2;

import "google/protobuf/any.proto";
import "google/protobuf/descriptor.proto";

message Payload {
  optional string text = 1;
}

message Meta {
  optional google.protobuf.Any detail = 1;
  optional group Tag = 2 {
    optional int32 code = 1;
  }
}

extend google.protobuf.MessageOptions {
  optional Meta meta = 50000;
  optional group ExtOpt = 50001 {
    optional int32 id = 1;
  }
}

message Record {
  option (meta) = {
    detail {
      [type.googleapis.com/p2.Payload] { text: "ok" }
    }
    Tag { code: 42 }
  };
  option (extopt).id = 7;

  optional float threshold = 1 [default = 2e8];
  optional group Nested = 2 {
    optional string label = 1;
  }
  oneof choice {
    group ChoiceGroup = 3 {
      optional int32 n = 1;
    }
  }
}
`
	accessor := func(name string) (io.ReadCloser, error) {
		if name == "p2.proto" {
			return io.NopCloser(strings.NewReader(src)), nil
		}
		return nil, fs.ErrNotExist
	}
	req := Request{
		Files:             []string{"p2.proto"},
		StandardImports:   true,
		SourceInfo:        true,
		ResolveExtensions: true,
		Accessor:          accessor,
	}

	set, err := CompileDescriptorSet(t.Context(), req)
	require.NoError(t, err)
	compiled, err := Compile(t.Context(), req)
	require.NoError(t, err)
	require.Len(t, compiled.Files, 1)

	var p2File *descriptorpb.FileDescriptorProto
	for _, f := range set.Files {
		if f.GetName() == "p2.proto" {
			p2File = f
			break
		}
	}
	require.NotNil(t, p2File)

	var record *descriptorpb.DescriptorProto
	for _, m := range p2File.GetMessageType() {
		if m.GetName() == "Record" {
			record = m
			break
		}
	}
	require.NotNil(t, record)
	assert.Equal(t, "2e+08", record.GetField()[0].GetDefaultValue())
	assert.Equal(t, descriptorpb.FieldDescriptorProto_TYPE_GROUP, record.GetField()[1].GetType())
	assert.Equal(t, ".p2.Record.Nested", record.GetField()[1].GetTypeName())
	assert.Equal(t, descriptorpb.FieldDescriptorProto_TYPE_GROUP, record.GetField()[2].GetType())
	assert.Equal(t, ".p2.Record.ChoiceGroup", record.GetField()[2].GetTypeName())
}
