package core

import (
	"context"
	"encoding/hex"
	"io"
	"io/fs"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/easyp-tech/easyp/internal/compilerbackend"
)

func TestMarshalDescriptorSetMatchesMarshal(t *testing.T) {
	t.Parallel()

	sources := map[string]string{
		"options.proto": `syntax = "proto2"; package custom; import "google/protobuf/descriptor.proto"; extend google.protobuf.MessageOptions { optional string note = 50001; }`,
		"shared.proto":  `syntax = "proto3"; package shared; message Value { string text = 1; map<string, int32> counts = 2; }`,
		"first.proto": `syntax = "proto3"; package app;
import "options.proto";
import "shared.proto";
// First documents a message with custom options.
message First {
  option (custom.note) = "kept";
  shared.Value value = 1;
}`,
		"second.proto": `syntax = "proto3"; package app; import "shared.proto"; message Second { repeated shared.Value items = 1; }`,
	}
	compiled, err := compilerbackend.CompileDescriptorSet(t.Context(), compilerbackend.Request{
		Files:           []string{"first.proto", "second.proto"},
		StandardImports: true,
		SourceInfo:      true,
		Accessor: func(name string) (io.ReadCloser, error) {
			content, ok := sources[name]
			if !ok {
				return nil, fs.ErrNotExist
			}
			return io.NopCloser(strings.NewReader(content)), nil
		},
	})
	require.NoError(t, err)
	all := compiled.Files
	require.Greater(t, len(all), 2)

	for _, files := range [][]*descriptorpb.FileDescriptorProto{all, all[:1], {}, nil} {
		want, err := proto.MarshalOptions{Deterministic: true}.Marshal(&descriptorpb.FileDescriptorSet{File: files})
		require.NoError(t, err)
		got, err := MarshalDescriptorSet(t.Context(), files)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = MarshalDescriptorSet(canceled, all)
	require.ErrorIs(t, err, context.Canceled)
}

func TestMarshalDescriptorSetOmitsProto3ZeroOptionFields(t *testing.T) {
	t.Parallel()

	const src = `syntax = "proto3";
package repro;
import "google/protobuf/descriptor.proto";

message Flag {
  bool on = 1;
  string name = 2;
}

extend google.protobuf.EnumValueOptions {
  Flag flag = 50000;
}

enum Feature {
  FEATURE_UNSPECIFIED = 0;
  FEATURE_A = 1 [(flag) = {on: false, name: "a"}];
}
`
	compiled, err := compilerbackend.CompileDescriptorSet(t.Context(), compilerbackend.Request{
		Files:           []string{"opt.proto"},
		StandardImports: true,
		SourceInfo:      true,
		Accessor: func(name string) (io.ReadCloser, error) {
			if name == "opt.proto" {
				return io.NopCloser(strings.NewReader(src)), nil
			}
			return nil, fs.ErrNotExist
		},
	})
	require.NoError(t, err)

	rawSet, err := MarshalDescriptorSet(t.Context(), compiled.Files)
	require.NoError(t, err)

	var decoded descriptorpb.FileDescriptorSet
	require.NoError(t, proto.Unmarshal(rawSet, &decoded))

	var optFile *descriptorpb.FileDescriptorProto
	for _, f := range decoded.GetFile() {
		if f.GetName() == "opt.proto" {
			optFile = f
			break
		}
	}
	require.NotNil(t, optFile)
	require.Len(t, optFile.GetEnumType(), 1)
	require.Len(t, optFile.GetEnumType()[0].GetValue(), 2)

	optBytes, err := proto.Marshal(optFile.GetEnumType()[0].GetValue()[1].GetOptions())
	require.NoError(t, err)
	// Extension 50000 (tag 0x82 0xb5 0x18), length 3, field 2 = "a" (0x12 0x01 0x61);
	// proto3 implicit-presence bool field 1 = false (0x08 0x00) must be omitted.
	require.Equal(t, "82b51803120161", hex.EncodeToString(optBytes))
}
