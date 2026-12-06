package core

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"unicode"

	"google.golang.org/protobuf/types/pluginpb"
)

// writeInsertionPoint applies a plugin response file that targets an insertion
// point (protoc's "@@protoc_insertion_point(NAME)" marker) to the already
// generated content of the target file.
//
// The inserted lines go right above every line that contains the marker and get
// that line's leading whitespace. Lines are joined with '\n'; "\r\n" endings are
// normalised and a final line break is not kept.
func writeInsertionPoint(
	_ context.Context,
	file *pluginpb.CodeGeneratorResponse_File,
	target io.Reader,
) ([]byte, error) {
	targetContent, err := readAllPresized(target)
	if err != nil {
		return nil, err
	}
	marker := []byte("@@protoc_insertion_point(" + file.GetInsertionPoint() + ")")
	insertedContent := []byte(file.GetContent())

	var out bytes.Buffer
	out.Grow(len(targetContent) + len(insertedContent) + 64)
	found := false
	for rest, first := targetContent, true; len(rest) > 0; first = false {
		var line []byte
		line, rest = cutLine(rest)
		if !first {
			out.WriteByte('\n')
		}
		if bytes.Contains(line, marker) {
			indent := line[:len(line)-len(bytes.TrimLeftFunc(line, unicode.IsSpace))]
			for ins := insertedContent; len(ins) > 0; {
				var insertedLine []byte
				insertedLine, ins = cutLine(ins)
				out.Write(indent)
				out.Write(insertedLine)
				out.WriteByte('\n')
			}
			found = true
		}
		out.Write(line)
	}
	if !found {
		return nil, fmt.Errorf("could not find insertion point %q in %q", file.GetInsertionPoint(), file.GetName())
	}
	return out.Bytes(), nil
}

// cutLine returns the first line of content without its "\n" or "\r\n" ending
// and the content that follows the line break. Content without a line break is
// returned whole as the line.
func cutLine(content []byte) (line, rest []byte) {
	line, rest, _ = bytes.Cut(content, []byte{'\n'})
	return bytes.TrimSuffix(line, []byte{'\r'}), rest
}

// readAllPresized reads r to the end, allocating once when r reports its length.
func readAllPresized(r io.Reader) ([]byte, error) {
	var buf bytes.Buffer
	if sized, ok := r.(interface{ Len() int }); ok {
		buf.Grow(sized.Len() + bytes.MinRead)
	}
	_, err := buf.ReadFrom(r)
	return buf.Bytes(), err
}
