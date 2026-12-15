package format

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// unifiedDiff returns the unified diff from orig to formatted the way buf
// format -d prints it: the system `diff -u` compares two temporary files and
// its header is rewritten to
//
//	diff -u <name>.orig <name>
//	--- <name>.orig\t<timestamp>
//	+++ <name>\t<timestamp>
//
// The system diff is used, not a Go implementation, because buf's output
// depends on it: GNU and Apple diff align some hunks differently, and only
// running the same program reproduces buf on each platform. The timestamps
// are the temporary files' and are kept in the platform's format.
//
// A diff that cannot be run, for example because no `diff` is in PATH, is a
// *Failure with buf's message.
func unifiedDiff(ctx context.Context, orig, formatted []byte, name string) ([]byte, error) {
	if bytes.Equal(orig, formatted) {
		return nil, nil
	}
	origFile, err := writeTemp(orig)
	if err != nil {
		return nil, fmt.Errorf("writeTemp: %w", err)
	}
	defer func() { _ = os.Remove(origFile) }()
	formattedFile, err := writeTemp(formatted)
	if err != nil {
		return nil, fmt.Errorf("writeTemp: %w", err)
	}
	defer func() { _ = os.Remove(formattedFile) }()

	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, "diff", "-u", origFile, formattedFile)
	cmd.Stdout = &out
	cmd.Stderr = &out
	err = cmd.Run()
	// An interrupt kills diff; that is no diff failure.
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, fmt.Errorf("Err: %w", ctxErr)
	}
	// diff exits with 1 when the files differ; like buf, any output counts.
	if out.Len() > 0 {
		return rewriteDiffHeader(out.Bytes(), filepath.ToSlash(name)), nil
	}
	if err == nil {
		err = errors.New("diff printed nothing for different files")
	}
	return nil, &Failure{Message: err.Error()}
}

func writeTemp(content []byte) (_ string, err error) {
	file, err := os.CreateTemp("", "")
	if err != nil {
		return "", fmt.Errorf("CreateTemp: %w", err)
	}
	_, err = file.Write(content)
	if err != nil {
		err = fmt.Errorf("Write: %w", err)
	}
	if closeErr := file.Close(); closeErr != nil && err == nil {
		err = fmt.Errorf("Close: %w", closeErr)
	}
	if err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}

// rewriteDiffHeader replaces the temporary file names in the first two lines
// of a unified diff with name.orig and name, keeps their timestamps and
// prepends the diff command line, like buf's tryModifyHeader.
func rewriteDiffHeader(diff []byte, name string) []byte {
	lines := bytes.SplitN(diff, []byte{'\n'}, 3)
	if len(lines) < 3 {
		return diff
	}
	timestamp := func(line []byte) []byte {
		if i := bytes.LastIndexByte(line, '\t'); i != -1 {
			return line[i:]
		}
		return nil
	}
	orig := name + ".orig"
	var out bytes.Buffer
	fmt.Fprintf(&out, "diff -u %s %s\n", orig, name)
	fmt.Fprintf(&out, "--- %s%s\n", orig, timestamp(lines[0]))
	fmt.Fprintf(&out, "+++ %s%s\n", name, timestamp(lines[1]))
	out.Write(lines[2])
	return out.Bytes()
}
