package core

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/pluginpb"
)

func insertionFile(point, content string) *pluginpb.CodeGeneratorResponse_File {
	return &pluginpb.CodeGeneratorResponse_File{
		Name:           proto.String("orders/v1/orders.pb.go"),
		InsertionPoint: proto.String(point),
		Content:        proto.String(content),
	}
}

func TestWriteInsertionPoint(t *testing.T) {
	t.Parallel()

	const generated = "package ordersv1\n" +
		"\n" +
		"// @@protoc_insertion_point(imports)\n" +
		"\n" +
		"type Order struct {\n" +
		"\t// @@protoc_insertion_point(struct_fields)\n" +
		"}\n"

	tests := []struct {
		name    string
		target  string
		point   string
		content string
		want    string
	}{
		{
			name:    "inserts above the marker without indentation",
			target:  generated,
			point:   "imports",
			content: "import \"time\"",
			want: "package ordersv1\n" +
				"\n" +
				"import \"time\"\n" +
				"// @@protoc_insertion_point(imports)\n" +
				"\n" +
				"type Order struct {\n" +
				"\t// @@protoc_insertion_point(struct_fields)\n" +
				"}",
		},
		{
			name:    "every inserted line gets the indentation of the marker line",
			target:  generated,
			point:   "struct_fields",
			content: "CreatedAt time.Time\nUpdatedAt time.Time\n",
			want: "package ordersv1\n" +
				"\n" +
				"// @@protoc_insertion_point(imports)\n" +
				"\n" +
				"type Order struct {\n" +
				"\tCreatedAt time.Time\n" +
				"\tUpdatedAt time.Time\n" +
				"\t// @@protoc_insertion_point(struct_fields)\n" +
				"}",
		},
		{
			name:    "non-ASCII whitespace counts as indentation",
			target:  "def build():\n　 # @@protoc_insertion_point(body)\n",
			point:   "body",
			content: "return Заказ()",
			want:    "def build():\n　 return Заказ()\n　 # @@protoc_insertion_point(body)",
		},
		{
			name:    "CRLF line endings are normalised to LF",
			target:  "a\r\n  // @@protoc_insertion_point(p)\r\nb\r\n",
			point:   "p",
			content: "x\r\ny",
			want:    "a\n  x\n  y\n  // @@protoc_insertion_point(p)\nb",
		},
		{
			name:    "content is inserted at every marker with that name",
			target:  "// @@protoc_insertion_point(p)\nmid\n    // @@protoc_insertion_point(p)",
			point:   "p",
			content: "z",
			want:    "z\n// @@protoc_insertion_point(p)\nmid\n    z\n    // @@protoc_insertion_point(p)",
		},
		{
			name:    "empty content leaves the file unchanged apart from the final line break",
			target:  generated,
			point:   "imports",
			content: "",
			want:    strings.TrimSuffix(generated, "\n"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := writeInsertionPoint(t.Context(), insertionFile(tt.point, tt.content), strings.NewReader(tt.target))
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(got))
		})
	}
}

func TestWriteInsertionPointErrors(t *testing.T) {
	t.Parallel()

	t.Run("unknown insertion point", func(t *testing.T) {
		t.Parallel()
		_, err := writeInsertionPoint(t.Context(), insertionFile("enum_values", "X = 1;"), strings.NewReader("// @@protoc_insertion_point(imports)\n"))
		require.EqualError(t, err, `could not find insertion point "enum_values" in "orders/v1/orders.pb.go"`)
	})
	t.Run("marker name must match exactly", func(t *testing.T) {
		t.Parallel()
		_, err := writeInsertionPoint(t.Context(), insertionFile("imports", "x"), strings.NewReader("// @@protoc_insertion_point(imports_extra)\n"))
		require.ErrorContains(t, err, "could not find insertion point")
	})
	t.Run("empty target", func(t *testing.T) {
		t.Parallel()
		_, err := writeInsertionPoint(t.Context(), insertionFile("imports", "x"), strings.NewReader(""))
		require.ErrorContains(t, err, "could not find insertion point")
	})
	t.Run("reader error is returned as is", func(t *testing.T) {
		t.Parallel()
		readErr := errors.New("disk is gone")
		_, err := writeInsertionPoint(t.Context(), insertionFile("imports", "x"), failingReader{err: readErr})
		require.ErrorIs(t, err, readErr)
	})
}

func TestWriteInsertionPointLongLines(t *testing.T) {
	t.Parallel()
	head := strings.Repeat("h", 200*1024)
	inserted := strings.Repeat("i", 150*1024)
	target := head + "\n  // @@protoc_insertion_point(big)\n"

	got, err := writeInsertionPoint(t.Context(), insertionFile("big", inserted+"\nend"), strings.NewReader(target))
	require.NoError(t, err)
	assert.Equal(t, head+"\n  "+inserted+"\n  end\n  // @@protoc_insertion_point(big)", string(got))
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

func BenchmarkWriteInsertionPoint(b *testing.B) {
	var target strings.Builder
	target.WriteString("package bench\n\n// @@protoc_insertion_point(imports)\n")
	for i := 0; i < 2000; i++ {
		target.WriteString("var generatedValue = \"some generated line of a typical length\"\n")
	}
	content := target.String()
	file := insertionFile("imports", "import \"strings\"\nimport \"time\"")

	b.ReportAllocs()
	for b.Loop() {
		if _, err := writeInsertionPoint(b.Context(), file, strings.NewReader(content)); err != nil {
			b.Fatal(err)
		}
	}
}
