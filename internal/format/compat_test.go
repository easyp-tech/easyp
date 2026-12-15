package format_test

import (
	"bytes"
	"errors"
	"flag"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/easyp-tech/easyprotoc/protoc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/easyp-tech/easyp/internal/format"
	"github.com/easyp-tech/easyp/internal/format/reference"
	"github.com/easyp-tech/easyp/internal/format/syntax"
)

// update regenerates expected outputs with the pinned buf. Expected outputs are
// never written by hand: CI runs TestCorpusMatchesReference without -update and
// fails when the committed files differ from what the pinned buf prints.
var update = flag.Bool("update", false, "regenerate compat corpus expected outputs with the pinned buf")

const corpusDir = "testdata/compat"

// deviationsDir holds EasyP's expected output for the corpus cases on which
// it deliberately differs from the pinned buf: deviations 6-9 of
// easyp-tech/easyp#259, buf defects that EasyP fixes instead of reproducing.
// These files mirror the corpus paths and are the only hand-reviewed
// expected outputs. The case's own .golden keeps what buf prints, as
// evidence, and is regenerated like every other one.
const deviationsDir = "testdata/deviations"

// deviations names the deviation each case under deviationsDir shows. When
// the pinned buf stops showing it, TestCorpusMatchesReference fails and the
// case's entry and expected output are removed.
var deviations = map[string]int{
	// buf sorts an option name written with spaces by a key without its
	// parenthesized components, then prints the name canonically, so
	// formatting its output sorts the header again.
	"header/options_noncanonical.proto":    6,
	"header/options_comment_in_name.proto": 6,
	// buf drops a comment before an omitted `,` or `;` in a message literal.
	"upstream/buf/proto2/option/v1/option_message_field.proto": 7,
	"comments/literal_separators.proto":                        7,
	// buf breaks a compound import path across lines.
	"grammar/compound_import.proto":                     9,
	"upstream/protocompile/parser/import/escapes.proto": 9,
	"grammar/compound_import_comments.proto":            9,
}

// corpusCase is one input and what the pinned buf makes of it: the
// formatted output in golden when buf formats it, or buf's stderr in stderr
// when buf rejects it. Exactly one of the two files exists.
type corpusCase struct {
	name   string
	input  string
	golden string
	stderr string
	// deviation is the path of EasyP's hand-reviewed expected output when
	// the case is listed in deviations, empty otherwise.
	deviation string
}

// expected returns the pinned buf's output for the case, or its stderr when
// buf rejects the input.
func (tc corpusCase) expected(t *testing.T) (golden []byte, stderr string) {
	t.Helper()
	if data, err := os.ReadFile(tc.stderr); err == nil {
		return nil, string(data)
	}
	golden, err := os.ReadFile(tc.golden)
	require.NoError(t, err, "expected output is missing; regenerate with go test ./internal/format -run TestCorpusMatchesReference -update")
	return golden, ""
}

func corpus(t *testing.T) []corpusCase {
	t.Helper()
	var cases []corpusCase
	err := filepath.WalkDir(corpusDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || filepath.Ext(path) != ".proto" {
			return nil
		}
		name, err := filepath.Rel(corpusDir, path)
		if err != nil {
			return err
		}
		tc := corpusCase{
			name:   filepath.ToSlash(name),
			input:  path,
			golden: strings.TrimSuffix(path, ".proto") + ".golden",
			stderr: strings.TrimSuffix(path, ".proto") + ".stderr",
		}
		if _, ok := deviations[tc.name]; ok {
			tc.deviation = filepath.Join(deviationsDir, strings.TrimSuffix(name, ".proto")+".golden")
		}
		cases = append(cases, tc)
		return nil
	})
	require.NoError(t, err)
	require.NotEmpty(t, cases)
	return cases
}

func TestCorpusMatchesReference(t *testing.T) {
	t.Parallel()
	buf := reference.Buf(t)

	for _, tc := range corpus(t) {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cmd := exec.CommandContext(t.Context(), buf, "format", filepath.Base(tc.input))
			cmd.Dir = filepath.Dir(tc.input)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			want, err := cmd.Output()
			var exitErr *exec.ExitError
			rejected := errors.As(err, &exitErr)
			if !rejected {
				require.NoError(t, err, stderr.String())
			}

			if *update {
				keep, drop, content := tc.golden, tc.stderr, want
				if rejected {
					keep, drop, content = tc.stderr, tc.golden, stderr.Bytes()
				}
				require.NoError(t, os.WriteFile(keep, content, 0o644))
				if err := os.Remove(drop); !errors.Is(err, fs.ErrNotExist) {
					require.NoError(t, err, "remove stale expected file")
				}
				return
			}
			golden, gotStderr := tc.expected(t)
			if rejected {
				assert.Equal(t, stderr.String(), gotStderr, "expected stderr differs from the pinned buf; regenerate it, never edit it by hand")
				return
			}
			assert.Empty(t, gotStderr, "the pinned buf formats this input; regenerate the expected output")
			assert.Equal(t, string(want), string(golden), "expected output differs from the pinned buf; regenerate it, never edit it by hand")
			if tc.deviation != "" {
				easyp, err := os.ReadFile(tc.deviation)
				require.NoError(t, err)
				assert.NotEqual(t, string(easyp), string(want),
					"the pinned buf no longer shows deviation %d here; remove the case from deviations and its expected output from %s", deviations[tc.name], deviationsDir)
			}
		})
	}
}

// TestCorpusFormatsLikeReference checks that every corpus case is printed
// exactly like the pinned buf prints it, unless the case shows one of buf's
// defects (deviations 6-9), in which case EasyP prints its hand-reviewed
// expected output from deviationsDir, and that formatting is idempotent.
func TestCorpusFormatsLikeReference(t *testing.T) {
	t.Parallel()

	for _, tc := range corpus(t) {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			input, err := os.ReadFile(tc.input)
			require.NoError(t, err)
			want, bufStderr := tc.expected(t)
			require.Empty(t, bufStderr, "the corpus holds only inputs the pinned buf formats")

			got, err := format.Source(input)
			require.NoError(t, err)
			if tc.deviation != "" {
				bufOut := want
				want, err = os.ReadFile(tc.deviation)
				require.NoError(t, err)
				require.NotEqual(t, string(bufOut), string(want), "buf no longer shows deviation %d here", deviations[tc.name])
			}
			assert.Equal(t, string(want), string(got))

			again, err := format.Source(got)
			require.NoError(t, err)
			assert.Equal(t, string(got), string(again), "formatting is not idempotent")
		})
	}
}

// TestDeviationsAreListed checks that deviationsDir holds an expected output
// exactly for the cases listed in deviations, each of which buf formats.
func TestDeviationsAreListed(t *testing.T) {
	t.Parallel()
	listed := map[string]bool{}
	for _, tc := range corpus(t) {
		if tc.deviation == "" {
			continue
		}
		listed[filepath.ToSlash(tc.deviation)] = true
		_, err := os.Stat(tc.golden)
		require.NoError(t, err, "%s: deviations apply to inputs the pinned buf formats", tc.name)
	}
	require.Len(t, listed, len(deviations), "every case listed in deviations must be in the corpus")
	err := filepath.WalkDir(deviationsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		assert.True(t, listed[filepath.ToSlash(path)], "%s: its case is not listed in deviations", path)
		delete(listed, filepath.ToSlash(path))
		return nil
	})
	require.NoError(t, err)
	assert.Empty(t, listed, "cases listed in deviations without an expected output")
}

// TestCorpusKeepsComments checks that formatting loses no comment text: the
// formatter may move comments, rewrite `//` to `/* */` and reindent block
// comments, but every comment's words survive.
func TestCorpusKeepsComments(t *testing.T) {
	t.Parallel()

	for _, tc := range corpus(t) {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			input, err := os.ReadFile(tc.input)
			require.NoError(t, err)

			got, err := format.Source(input)
			require.NoError(t, err)
			want := commentTexts(t, input)
			slices.Sort(want)
			assert.Equal(t, want, commentTexts(t, got))
		})
	}
}

// TestCorpusKeepsSchema checks that formatting does not change the meaning
// of a file: every corpus input that easyprotoc compiles, with its imports
// resolved from its directory, compiles to the same descriptor after
// formatting. Inputs that do not compile (missing imports, deliberately odd
// sources) are skipped.
func TestCorpusKeepsSchema(t *testing.T) {
	t.Parallel()

	compiled := 0
	for _, tc := range corpus(t) {
		input, err := os.ReadFile(tc.input)
		require.NoError(t, err)
		name := filepath.Base(tc.input)
		dir := protoc.DirResolver(filepath.Dir(tc.input))
		compile := func(src []byte) (*descriptorpb.FileDescriptorSet, error) {
			result, err := protoc.Compile(t.Context(), []string{name},
				protoc.WithResolver(protoc.MultiResolver{protoc.MemResolver{name: src}, dir}),
				protoc.WithStandardImports(true),
			)
			if err != nil {
				return nil, err
			}
			return result.DescriptorSet(), nil
		}
		if parsed, err := syntax.Parse(input); err != nil || len(parsed.Errors()) > 0 {
			// Broken inputs have no schema to keep (and some make the
			// easyprotoc v0.2.0 parser panic).
			continue
		}
		want, err := compile(input)
		if err != nil {
			continue
		}
		compiled++
		t.Run(tc.name, func(t *testing.T) {
			got, err := format.Source(input)
			require.NoError(t, err)
			gotSet, err := compile(got)
			require.NoError(t, err)
			assert.True(t, proto.Equal(sortImports(want), sortImports(gotSet)), "descriptor changed by formatting")
		})
	}
	t.Logf("%d corpus inputs compile", compiled)
	assert.NotZero(t, compiled)
}

// sortImports sorts the dependencies of every file, keeping the public and
// weak markers on the same imports: the formatter sorts imports, which
// changes only their order.
func sortImports(set *descriptorpb.FileDescriptorSet) *descriptorpb.FileDescriptorSet {
	set = proto.CloneOf(set)
	for _, file := range set.GetFile() {
		deps := file.GetDependency()
		public := make(map[string]bool)
		for _, i := range file.GetPublicDependency() {
			public[deps[i]] = true
		}
		weak := make(map[string]bool)
		for _, i := range file.GetWeakDependency() {
			weak[deps[i]] = true
		}
		slices.Sort(deps)
		file.PublicDependency, file.WeakDependency = nil, nil
		for i, dep := range deps {
			if public[dep] {
				file.PublicDependency = append(file.PublicDependency, int32(i))
			}
			if weak[dep] {
				file.WeakDependency = append(file.WeakDependency, int32(i))
			}
		}
	}
	return set
}

// commentTexts returns the sorted texts of the comments in src without
// comment markers and whitespace.
func commentTexts(t *testing.T, src []byte) []string {
	t.Helper()
	f, err := syntax.Parse(src)
	require.NoError(t, err)
	var texts []string
	for i := range f.Len() {
		if !f.IsComment(i) {
			continue
		}
		text := string(f.Text(i))
		if body, ok := strings.CutPrefix(text, "//"); ok {
			text = body
		} else {
			text = strings.TrimSuffix(strings.TrimPrefix(text, "/*"), "*/")
		}
		texts = append(texts, strings.Join(strings.Fields(text), ""))
	}
	slices.Sort(texts)
	return texts
}
