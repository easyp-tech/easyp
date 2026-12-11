package build

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/encoding/prototext"

	"github.com/easyp-tech/easyp/internal/core"
)

// Format identifies the serialized representation of a FileDescriptorSet.
// The zero value is reserved as unset and rejected by Encode.
type Format int

const (
	_ Format = iota
	// FormatBinPB encodes a deterministic binary protobuf FileDescriptorSet.
	FormatBinPB
	// FormatJSON encodes a deterministic compact JSON FileDescriptorSet.
	FormatJSON
	// FormatTxtPB encodes a human-readable textproto FileDescriptorSet.
	FormatTxtPB
)

// String returns the canonical CLI spelling of a Format.
func (f Format) String() string {
	switch f {
	case FormatBinPB:
		return "binpb"
	case FormatJSON:
		return "json"
	case FormatTxtPB:
		return "txtpb"
	default:
		return ""
	}
}

// ParseFormat parses a CLI --output-format value. An empty string returns the
// zero value so callers can distinguish explicit flags from auto-detection.
func ParseFormat(raw string) (Format, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return 0, nil
	case "binpb":
		return FormatBinPB, nil
	case "json":
		return FormatJSON, nil
	case "txtpb":
		return FormatTxtPB, nil
	default:
		return 0, fmt.Errorf("unsupported output format %q (expected binpb, json, or txtpb)", raw)
	}
}

// Compression identifies the outer compression wrapper applied to build output.
// The zero value is reserved as unset and rejected by Encode.
type Compression int

const (
	_ Compression = iota
	// CompressionNone leaves serialized output uncompressed.
	CompressionNone
	// CompressionGzip wraps serialized output in a deterministic gzip stream.
	CompressionGzip
)

// String returns the canonical CLI spelling of a Compression.
func (c Compression) String() string {
	switch c {
	case CompressionNone:
		return "none"
	case CompressionGzip:
		return "gzip"
	default:
		return ""
	}
}

// ParseCompression parses a CLI --compression value. An empty string returns
// the zero value so callers can distinguish explicit flags from auto-detection.
func ParseCompression(raw string) (Compression, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return 0, nil
	case "none":
		return CompressionNone, nil
	case "gzip":
		return CompressionGzip, nil
	default:
		return 0, fmt.Errorf("unsupported compression %q (expected none or gzip)", raw)
	}
}

// ResolveOutputEncoding determines concrete Format and Compression values from
// the output destination and any explicit overrides.
func ResolveOutputEncoding(output string, format Format, compression Compression) (Format, Compression) {
	inferredFormat := FormatBinPB
	inferredCompression := CompressionNone

	if output != "" && output != "-" {
		lower := strings.ToLower(output)
		if strings.HasSuffix(lower, ".gz") {
			inferredCompression = CompressionGzip
			lower = strings.TrimSuffix(lower, ".gz")
		}
		switch {
		case strings.HasSuffix(lower, ".json"):
			inferredFormat = FormatJSON
		case strings.HasSuffix(lower, ".txtpb"), strings.HasSuffix(lower, ".textproto"):
			inferredFormat = FormatTxtPB
		default:
			inferredFormat = FormatBinPB
		}
	}

	if format == 0 {
		format = inferredFormat
	}
	if compression == 0 {
		compression = inferredCompression
	}
	return format, compression
}

// Encode serializes a build Result into the requested format and compression.
func Encode(ctx context.Context, res *Result, format Format, compression Compression) ([]byte, error) {
	if res == nil || res.DescriptorSet == nil {
		return nil, fmt.Errorf("empty build result")
	}

	var encoded []byte
	var err error
	switch format {
	case FormatBinPB:
		encoded, err = core.MarshalDescriptorSet(ctx, res.DescriptorSet.GetFile())
		if err != nil {
			return nil, fmt.Errorf("MarshalDescriptorSet: %w", err)
		}
	case FormatJSON:
		raw, marshalErr := (protojson.MarshalOptions{Resolver: res.Types}).Marshal(res.DescriptorSet)
		if marshalErr != nil {
			return nil, fmt.Errorf("Marshal: %w", marshalErr)
		}
		var compact bytes.Buffer
		compact.Grow(len(raw) + 1)
		if compactErr := json.Compact(&compact, raw); compactErr != nil {
			return nil, fmt.Errorf("Compact: %w", compactErr)
		}
		compact.WriteByte('\n')
		encoded = compact.Bytes()
	case FormatTxtPB:
		encoded, err = (prototext.MarshalOptions{
			Multiline: true,
			Indent:    "  ",
			Resolver:  res.Types,
		}).Marshal(res.DescriptorSet)
		if err != nil {
			return nil, fmt.Errorf("Marshal: %w", err)
		}
	default:
		return nil, fmt.Errorf("invalid output format %d", format)
	}

	switch compression {
	case CompressionNone:
		return encoded, nil
	case CompressionGzip:
		return compressGzip(encoded)
	default:
		return nil, fmt.Errorf("invalid compression %d", compression)
	}
}

func compressGzip(raw []byte) ([]byte, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	// Fixed header metadata keeps .gz outputs reproducible across runs and hosts.
	gz.ModTime = time.Time{}
	gz.OS = 255
	if _, err := gz.Write(raw); err != nil {
		closeErr := gz.Close()
		if closeErr != nil {
			return nil, errors.Join(fmt.Errorf("Write: %w", err), fmt.Errorf("Close: %w", closeErr))
		}
		return nil, fmt.Errorf("Write: %w", err)
	}
	if err := gz.Close(); err != nil {
		return nil, fmt.Errorf("Close: %w", err)
	}
	return buf.Bytes(), nil
}
