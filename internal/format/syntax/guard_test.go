package syntax_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/easyp-tech/easyp/internal/format/syntax"
)

func TestFirstLostFindsDroppedSource(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		src, out  string
		line, col int
	}{
		{
			name: "dropped body",
			src:  "mesage Bad {\n  int32 a = 1;\n}\n",
			out:  "mesage Bad\n",
			line: 2, col: 3,
		},
		{
			name: "dropped number",
			src:  "message M {\n  int32 a = 1 + 2;\n}\n",
			out:  "message M {\n  int32 a = 1\n}\n",
			line: 2, col: 17,
		},
		{
			name: "dropped unterminated string",
			src:  "option a = \"x;\n",
			out:  "option a =\n",
			line: 1, col: 12,
		},
		{
			name: "dropped non-ASCII identifier",
			src:  "message Привет {}\n",
			out:  "message {}\n",
			line: 1, col: 9,
		},
		{
			// protocompile parses nothing in a file that is not UTF-8, so
			// buf prints it empty.
			name: "file with invalid UTF-8",
			src:  "// \xff\n\"\xff\"\n",
			out:  "",
			line: 2, col: 1,
		},
		{
			name: "second occurrence dropped",
			src:  "a b a",
			out:  "a b",
			line: 1, col: 5,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			lost, err := syntax.FirstLost([]byte(tt.src), []byte(tt.out))
			require.NoError(t, err)
			require.NotNil(t, lost)
			assert.Equal(t, tt.line, lost.Line)
			assert.Equal(t, tt.col, lost.Column)
		})
	}
}

func TestFirstLostAllowsLayoutChanges(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		src, out string
	}{
		{name: "reordered imports", src: `import "b.proto"; import "a.proto";`, out: "import \"a.proto\";\nimport \"b.proto\";\n"},
		{name: "punctuation and comments", src: "option (a) = <b: 1, c: 2>; // x\n", out: "option (a) = {\n  b: 1\n  c: 2\n}; /* x */\n"},
		{name: "unrecognized bytes", src: "@@@ message M {}", out: "message M {}\n"},
		{name: "byte order mark", src: "\xEF\xBB\xBFsyntax = \"proto3\";", out: "syntax = \"proto3\";\n"},
		// buf prints path components tightly, and an identifier before a
		// string lexes as one prefixed string.
		{name: "identifier joined to a string", src: `option(x "a" "b" "c")=1;`, out: "option (x\"a\"\"b\"\"c\") = 1;\n"},
		{name: "prefixed string split", src: `option(A"0")=1;`, out: "option (A \"0\") = 1;\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			lost, err := syntax.FirstLost([]byte(tt.src), []byte(tt.out))
			require.NoError(t, err)
			assert.Nil(t, lost)
		})
	}
}
