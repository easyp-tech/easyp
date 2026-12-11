package build_test

import (
	"bytes"
	"compress/gzip"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/easyp-tech/easyp/internal/build"
	"github.com/easyp-tech/easyp/internal/logger"
)

func buildExtensionFixture(t *testing.T) *build.Result {
	t.Helper()
	root := t.TempDir()
	writeTestFile(t, root, "protobuf.mod", "module github.com/acme/ext\nroots proto\n")
	writeTestFile(t, root, "proto/ext/v1/opts.proto", `syntax = "proto2";
package ext.v1;
import "google/protobuf/descriptor.proto";
extend google.protobuf.MethodOptions {
  optional string route = 50010;
}
`)
	writeTestFile(t, root, "proto/svc/v1/svc.proto", `syntax = "proto3";
package svc.v1;
import "ext/v1/opts.proto";
message PingRequest {}
message PingResponse {}
service PingService {
  rpc Ping(PingRequest) returns (PingResponse) {
    option (ext.v1.route) = "/v1/ping";
  }
}
`)

	res, err := build.Build(t.Context(), logger.NewNop(), nil, build.Request{
		WorkDir:           root,
		Paths:             []string{"proto/svc/v1"},
		ExcludeImports:    true,
		ResolveExtensions: true,
	})
	require.NoError(t, err)
	require.Equal(t, []string{"svc/v1/svc.proto"}, descriptorNames(res.DescriptorSet))
	return res
}

func TestParseFormatAndCompression(t *testing.T) {
	t.Parallel()

	formatTests := []struct {
		name    string
		input   string
		want    build.Format
		wantErr bool
	}{
		{name: "empty_unset", input: "", want: 0},
		{name: "binpb", input: "binpb", want: build.FormatBinPB},
		{name: "json_upper", input: "JSON", want: build.FormatJSON},
		{name: "txtpb_trimmed", input: " txtpb ", want: build.FormatTxtPB},
		{name: "invalid", input: "yaml", wantErr: true},
	}
	for _, tt := range formatTests {
		t.Run("format_"+tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := build.ParseFormat(tt.input)
			if tt.wantErr {
				require.ErrorContains(t, err, "unsupported output format")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}

	compressionTests := []struct {
		name    string
		input   string
		want    build.Compression
		wantErr bool
	}{
		{name: "empty_unset", input: "", want: 0},
		{name: "none", input: "none", want: build.CompressionNone},
		{name: "gzip_upper", input: "GZIP", want: build.CompressionGzip},
		{name: "invalid_zstd", input: "zstd", wantErr: true},
	}
	for _, tt := range compressionTests {
		t.Run("compression_"+tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := build.ParseCompression(tt.input)
			if tt.wantErr {
				require.ErrorContains(t, err, "unsupported compression")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestResolveOutputEncoding(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		output          string
		explicitFormat  build.Format
		explicitComp    build.Compression
		wantFormat      build.Format
		wantCompression build.Compression
	}{
		{name: "pb_defaults_to_binpb_none", output: "out/api.pb", wantFormat: build.FormatBinPB, wantCompression: build.CompressionNone},
		{name: "binpb_gz", output: "out/api.binpb.gz", wantFormat: build.FormatBinPB, wantCompression: build.CompressionGzip},
		{name: "json_file", output: "out/api.json", wantFormat: build.FormatJSON, wantCompression: build.CompressionNone},
		{name: "json_gz_file", output: "out/api.json.gz", wantFormat: build.FormatJSON, wantCompression: build.CompressionGzip},
		{name: "txtpb_file", output: "out/api.txtpb", wantFormat: build.FormatTxtPB, wantCompression: build.CompressionNone},
		{name: "textproto_gz_file", output: "out/api.textproto.gz", wantFormat: build.FormatTxtPB, wantCompression: build.CompressionGzip},
		{name: "stdout_defaults_to_binpb", output: "-", wantFormat: build.FormatBinPB, wantCompression: build.CompressionNone},
		{name: "explicit_overrides_extension", output: "out/api.pb.gz", explicitFormat: build.FormatJSON, explicitComp: build.CompressionNone, wantFormat: build.FormatJSON, wantCompression: build.CompressionNone},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			gotFormat, gotComp := build.ResolveOutputEncoding(tt.output, tt.explicitFormat, tt.explicitComp)
			assert.Equal(t, tt.wantFormat, gotFormat)
			assert.Equal(t, tt.wantCompression, gotComp)
		})
	}
}

func TestEncodeFormatsDeterminismAndCustomOptions(t *testing.T) {
	t.Parallel()

	t.Run("binpb_deterministic_and_roundtrips", func(t *testing.T) {
		t.Parallel()
		res := buildExtensionFixture(t)
		first, err := build.Encode(t.Context(), res, build.FormatBinPB, build.CompressionNone)
		require.NoError(t, err)
		second, err := build.Encode(t.Context(), res, build.FormatBinPB, build.CompressionNone)
		require.NoError(t, err)
		assert.Equal(t, first, second)

		var decoded descriptorpb.FileDescriptorSet
		require.NoError(t, (proto.UnmarshalOptions{Resolver: res.Types}).Unmarshal(first, &decoded))
		assert.True(t, proto.Equal(res.DescriptorSet, &decoded))
	})

	t.Run("binpb_gzip_deterministic_and_decompresses", func(t *testing.T) {
		t.Parallel()
		res := buildExtensionFixture(t)
		first, err := build.Encode(t.Context(), res, build.FormatBinPB, build.CompressionGzip)
		require.NoError(t, err)
		second, err := build.Encode(t.Context(), res, build.FormatBinPB, build.CompressionGzip)
		require.NoError(t, err)
		assert.Equal(t, first, second)

		gz, err := gzip.NewReader(bytes.NewReader(first))
		require.NoError(t, err)
		defer func() { assert.NoError(t, gz.Close()) }()
		plain, err := io.ReadAll(gz)
		require.NoError(t, err)

		var decoded descriptorpb.FileDescriptorSet
		require.NoError(t, (proto.UnmarshalOptions{Resolver: res.Types}).Unmarshal(plain, &decoded))
		assert.True(t, proto.Equal(res.DescriptorSet, &decoded))
	})

	t.Run("json_compact_deterministic_and_preserves_custom_options_even_when_imports_excluded", func(t *testing.T) {
		t.Parallel()
		res := buildExtensionFixture(t)
		first, err := build.Encode(t.Context(), res, build.FormatJSON, build.CompressionNone)
		require.NoError(t, err)
		second, err := build.Encode(t.Context(), res, build.FormatJSON, build.CompressionNone)
		require.NoError(t, err)
		assert.Equal(t, first, second)
		assert.Contains(t, string(first), `"[ext.v1.route]":"/v1/ping"`)
		assert.True(t, strings.HasSuffix(string(first), "\n"))
		assert.Equal(t, 1, bytes.Count(first, []byte("\n")))

		var decoded descriptorpb.FileDescriptorSet
		require.NoError(t, (protojson.UnmarshalOptions{Resolver: res.Types}).Unmarshal(first, &decoded))
		assert.True(t, proto.Equal(res.DescriptorSet, &decoded))
	})

	t.Run("txtpb_preserves_custom_options_and_roundtrips", func(t *testing.T) {
		t.Parallel()
		res := buildExtensionFixture(t)
		encoded, err := build.Encode(t.Context(), res, build.FormatTxtPB, build.CompressionNone)
		require.NoError(t, err)
		assert.Contains(t, string(encoded), "[ext.v1.route]")
		assert.Contains(t, string(encoded), "/v1/ping")

		var decoded descriptorpb.FileDescriptorSet
		require.NoError(t, (prototext.UnmarshalOptions{Resolver: res.Types}).Unmarshal(encoded, &decoded))
		assert.True(t, proto.Equal(res.DescriptorSet, &decoded))
	})

	t.Run("unset_enum_values_are_rejected", func(t *testing.T) {
		t.Parallel()
		res := buildExtensionFixture(t)
		_, err := build.Encode(t.Context(), res, 0, build.CompressionNone)
		require.ErrorContains(t, err, "invalid output format")
		_, err = build.Encode(t.Context(), res, build.FormatBinPB, 0)
		require.ErrorContains(t, err, "invalid compression")
	})
}
