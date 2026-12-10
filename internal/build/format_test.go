package build

import (
	"bytes"
	"compress/gzip"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/easyp-tech/easyp/internal/logger"
)

func TestParseFormatAndCompression(t *testing.T) {
	t.Parallel()

	formatTests := []struct {
		name    string
		input   string
		want    Format
		wantErr bool
	}{
		{name: "empty_unset", input: "", want: 0},
		{name: "binpb", input: "binpb", want: FormatBinPB},
		{name: "json_upper", input: "JSON", want: FormatJSON},
		{name: "txtpb_trimmed", input: " txtpb ", want: FormatTxtPB},
		{name: "invalid", input: "yaml", wantErr: true},
	}
	for _, tt := range formatTests {
		t.Run("format_"+tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParseFormat(tt.input)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}

	compressionTests := []struct {
		name    string
		input   string
		want    Compression
		wantErr bool
	}{
		{name: "empty_unset", input: "", want: 0},
		{name: "none", input: "none", want: CompressionNone},
		{name: "gzip_upper", input: "GZIP", want: CompressionGzip},
		{name: "invalid_zstd", input: "zstd", wantErr: true},
	}
	for _, tt := range compressionTests {
		t.Run("compression_"+tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParseCompression(tt.input)
			if tt.wantErr {
				require.Error(t, err)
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
		explicitFormat  Format
		explicitComp    Compression
		wantFormat      Format
		wantCompression Compression
	}{
		{name: "pb_defaults_to_binpb_none", output: "out/api.pb", wantFormat: FormatBinPB, wantCompression: CompressionNone},
		{name: "binpb_gz", output: "out/api.binpb.gz", wantFormat: FormatBinPB, wantCompression: CompressionGzip},
		{name: "json_file", output: "out/api.json", wantFormat: FormatJSON, wantCompression: CompressionNone},
		{name: "json_gz_file", output: "out/api.json.gz", wantFormat: FormatJSON, wantCompression: CompressionGzip},
		{name: "txtpb_file", output: "out/api.txtpb", wantFormat: FormatTxtPB, wantCompression: CompressionNone},
		{name: "textproto_gz_file", output: "out/api.textproto.gz", wantFormat: FormatTxtPB, wantCompression: CompressionGzip},
		{name: "stdout_defaults_to_binpb", output: "-", wantFormat: FormatBinPB, wantCompression: CompressionNone},
		{name: "explicit_overrides_extension", output: "out/api.pb.gz", explicitFormat: FormatJSON, explicitComp: CompressionNone, wantFormat: FormatJSON, wantCompression: CompressionNone},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			gotFormat, gotComp := ResolveOutputEncoding(tt.output, tt.explicitFormat, tt.explicitComp)
			assert.Equal(t, tt.wantFormat, gotFormat)
			assert.Equal(t, tt.wantCompression, gotComp)
		})
	}
}

func TestEncodeFormatsDeterminismAndCustomOptions(t *testing.T) {
	t.Parallel()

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

	res, err := Build(t.Context(), logger.NewNop(), nil, Request{
		WorkDir:           root,
		Paths:             []string{"proto/svc/v1"},
		ExcludeImports:    true,
		ResolveExtensions: true,
	})
	require.NoError(t, err)
	require.Equal(t, []string{"svc/v1/svc.proto"}, descriptorNames(res.DescriptorSet))

	t.Run("binpb_deterministic_and_roundtrips", func(t *testing.T) {
		t.Parallel()
		first, err := Encode(t.Context(), res, FormatBinPB, CompressionNone)
		require.NoError(t, err)
		second, err := Encode(t.Context(), res, FormatBinPB, CompressionNone)
		require.NoError(t, err)
		assert.Equal(t, first, second)

		var decoded descriptorpb.FileDescriptorSet
		require.NoError(t, (proto.UnmarshalOptions{Resolver: res.Types}).Unmarshal(first, &decoded))
		assert.True(t, proto.Equal(res.DescriptorSet, &decoded))
	})

	t.Run("binpb_gzip_deterministic_and_decompresses", func(t *testing.T) {
		t.Parallel()
		first, err := Encode(t.Context(), res, FormatBinPB, CompressionGzip)
		require.NoError(t, err)
		second, err := Encode(t.Context(), res, FormatBinPB, CompressionGzip)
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

	t.Run("json_deterministic_and_preserves_custom_options_even_when_imports_excluded", func(t *testing.T) {
		t.Parallel()
		first, err := Encode(t.Context(), res, FormatJSON, CompressionNone)
		require.NoError(t, err)
		second, err := Encode(t.Context(), res, FormatJSON, CompressionNone)
		require.NoError(t, err)
		assert.Equal(t, first, second)
		assert.Contains(t, string(first), `"[ext.v1.route]": "/v1/ping"`)

		var decoded descriptorpb.FileDescriptorSet
		require.NoError(t, (protojson.UnmarshalOptions{Resolver: res.Types}).Unmarshal(first, &decoded))
		assert.True(t, proto.Equal(res.DescriptorSet, &decoded))
	})

	t.Run("txtpb_preserves_custom_options_and_roundtrips", func(t *testing.T) {
		t.Parallel()
		encoded, err := Encode(t.Context(), res, FormatTxtPB, CompressionNone)
		require.NoError(t, err)
		assert.Contains(t, string(encoded), "[ext.v1.route]")
		assert.Contains(t, string(encoded), "/v1/ping")

		var decoded descriptorpb.FileDescriptorSet
		require.NoError(t, (prototext.UnmarshalOptions{Resolver: res.Types}).Unmarshal(encoded, &decoded))
		assert.True(t, proto.Equal(res.DescriptorSet, &decoded))
	})

	t.Run("unset_enum_values_are_rejected", func(t *testing.T) {
		t.Parallel()
		_, err := Encode(t.Context(), res, 0, CompressionNone)
		require.Error(t, err)
		_, err = Encode(t.Context(), res, FormatBinPB, 0)
		require.Error(t, err)
	})
}
