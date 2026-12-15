package main

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/easyp-tech/easyp/internal/api"
)

// Cases use t.Chdir and therefore stay sequential.
func TestFormatSelectionMatchesBuf(t *testing.T) {
	cases := []formatModeCase{
		{name: "path dir", files: modeFiles, args: []string{"--path", "a"}},
		{name: "path file", files: modeFiles, args: []string{"--path", "a/x.proto"}},
		{name: "path union", files: modeFiles, args: []string{"--path", "a/x.proto", "--path", "sub"}},
		{name: "path comma list", files: modeFiles, args: []string{"--path", "a,sub"}},
		{name: "path dot slash and trailing slash", files: modeFiles, args: []string{"--path", "./a/", "--path", "sub/"}},
		{name: "path absolute", files: modeFiles, args: []string{"--path", rootPlaceholder + "/a"}},
		{name: "path missing", files: modeFiles, args: []string{"--path", "nope"}},
		{name: "path nested twice", files: modeFiles, args: []string{"--path", "a", "--path", "a/x.proto"}},
		{name: "path from subdir", files: modeFiles, cwd: "a", args: []string{"--path", "x.proto"}},
		{name: "path with input", files: modeFiles, args: []string{"--path", "a/x.proto", "a"}},
		{name: "path outside input", files: modeFiles, args: []string{"--path", "sub", "a"}},
		{name: "path partly outside input", files: modeFiles, args: []string{"--path", "a/x.proto", "--path", "sub", "a"}},
		{name: "path missing inside input", files: modeFiles, args: []string{"--path", "a/nope", "a"}},
		{name: "path equals input", files: modeFiles, args: []string{"--path", "./a", "a"}},
		{name: "path equals cwd", files: modeFiles, args: []string{"--path", "."}},
		{name: "path with proto file input", files: modeFiles, args: []string{"--path", "a/x.proto", "a/x.proto"}},
		{name: "path with write", files: modeFiles, args: []string{"-w", "--path", "a/x.proto"}},
		{name: "exclude dir", files: modeFiles, args: []string{"--exclude-path", "a"}},
		{name: "exclude file", files: modeFiles, args: []string{"--exclude-path", "a/x.proto"}},
		{name: "exclude everything", files: modeFiles, args: []string{"--exclude-path", "a", "--exclude-path", "sub"}},
		{name: "exclude missing", files: modeFiles, args: []string{"--exclude-path", "nope"}},
		{name: "exclude outside input", files: modeFiles, args: []string{"--exclude-path", "sub", "a"}},
		{name: "exclude equals input", files: modeFiles, args: []string{"--exclude-path", "a", "a"}},
		{name: "exclude equals cwd", files: modeFiles, args: []string{"--exclude-path", "."}},
		{name: "exclude with proto file input", files: modeFiles, args: []string{"--exclude-path", "a/ok.proto", "a/x.proto"}},
		{name: "path and exclude", files: modeFiles, args: []string{"--path", "a", "--exclude-path", "a/x.proto"}},
		{name: "path and exclude same", files: modeFiles, args: []string{"--path", "./a/", "--exclude-path", "a"}},
		{name: "path and exclude same file", files: modeFiles, args: []string{"--path", "a/x.proto", "--exclude-path", "a/x.proto", "a"}},
		{name: "exclude contains path", files: modeFiles, args: []string{"--exclude-path", "a", "--path", "a/x.proto"}},
		{name: "exclude with write", files: modeFiles, args: []string{"-w", "--exclude-path", "sub"}},

		// Deviation 1: what --path or the path argument names is formatted
		// even inside a directory skipped without a path.
		{name: "path selects skipped dir", files: map[string]string{"easyp_vendor/v.proto": "message.proto", "a.proto": "enum.proto"}, args: []string{"--path", "easyp_vendor"}},
		{name: "path selects file in hidden dir", files: map[string]string{".hidden/h.proto": "message.proto", ".hidden/i.proto": "enum.proto"}, args: []string{"--path", ".hidden/h.proto"}},
		{name: "path selects hidden file", files: map[string]string{".h.proto": "message.proto", "a.proto": "enum.proto"}, args: []string{"--path", ".h.proto", "--path", "a.proto"}},
		{name: "write explicit file in skipped dir", files: map[string]string{"node_modules/p/n.proto": "message.proto"}, args: []string{"-w", "node_modules/p/n.proto"}},
		{name: "write explicit skipped dir", files: map[string]string{"node_modules/p/n.proto": "message.proto"}, args: []string{"-w", "node_modules"}},

		// Native separators: backslashes on Windows.
		{name: "native path argument", files: modeFiles, args: []string{"-w", filepath.FromSlash("a/x.proto")}},
		{name: "native path flags", files: modeFiles, args: []string{"--path", filepath.FromSlash("a/x.proto"), "--exclude-path", filepath.FromSlash("sub/c.proto")}},
		{name: "native output dir", files: modeFiles, args: []string{"-o", filepath.FromSlash("out/nested"), filepath.FromSlash("a/")}},
		{name: "native stdin path", stdin: unformattedProto, args: []string{"--stdin-filepath", filepath.FromSlash("foo/bar.proto")}},
		{name: "native same path error", files: modeFiles, args: []string{"--path", filepath.FromSlash("a/x.proto"), "--exclude-path", "a/x.proto"}},

		{name: "symlinks followed", files: map[string]string{"real/r.proto": "message.proto"}, links: map[string]string{"linkdir": "real", "zfile.proto": "real/r.proto"}},
		{name: "symlink to file", files: map[string]string{"real/r.proto": "message.proto"}, links: map[string]string{"lf.proto": "real/r.proto"}},
		{name: "symlink seen twice", files: map[string]string{"real/r.proto": "message.proto"}, links: map[string]string{"linkdir": "real", "linkfile.proto": "real/r.proto"}},
		{name: "symlink outside input", files: map[string]string{"in/real/r.proto": "message.proto", "ext/e.proto": "enum.proto"}, links: map[string]string{"in/extlink": "../ext"}, cwd: "in"},
		{name: "symlink loop", files: map[string]string{"real/r.proto": "message.proto"}, links: map[string]string{"real/loop": ".."}},
		{name: "broken symlink", files: map[string]string{"real/r.proto": "message.proto"}, links: map[string]string{"broken.proto": "nope.proto", "brokendir": "nope"}},
		{name: "symlinks disabled", files: map[string]string{"real/r.proto": "message.proto"}, links: map[string]string{"linkdir": "real", "lf.proto": "real/r.proto"}, args: []string{"--disable-symlinks"}},
		{name: "symlinked input dir", files: map[string]string{"real/r.proto": "message.proto"}, links: map[string]string{"linkdir": "real"}, args: []string{"linkdir"}},
		{name: "symlinked input dir disabled", files: map[string]string{"real/r.proto": "message.proto"}, links: map[string]string{"linkdir": "real"}, args: []string{"--disable-symlinks", "linkdir"}},
		{name: "symlinked input file", files: map[string]string{"real/r.proto": "message.proto"}, links: map[string]string{"lf.proto": "real/r.proto"}, args: []string{"lf.proto"}},
		{name: "symlinked input file disabled", files: map[string]string{"real/r.proto": "message.proto"}, links: map[string]string{"lf.proto": "real/r.proto"}, args: []string{"--disable-symlinks", "lf.proto"}},
		{name: "path through symlink", files: map[string]string{"real/r.proto": "message.proto"}, links: map[string]string{"linkdir": "real"}, args: []string{"--path", "linkdir"}},
		{name: "path through symlink disabled", files: map[string]string{"real/r.proto": "message.proto"}, links: map[string]string{"linkdir": "real"}, args: []string{"--disable-symlinks", "--path", "linkdir"}},
		{name: "write through symlinks", files: map[string]string{"real/r.proto": "message.proto", "real/s.proto": "enum.proto"}, links: map[string]string{"linkdir": "real", "lf.proto": "real/s.proto"}, args: []string{"-w"}},
		{name: "write symlinks disabled", files: map[string]string{"real/r.proto": "message.proto"}, links: map[string]string{"lf.proto": "real/r.proto"}, args: []string{"-w", "--disable-symlinks", "lf.proto"}},
		// buf reads a .proto file input from its directory; with symlinks
		// disabled a symlinked directory holds no files.
		{name: "write file below symlinked dir disabled", files: map[string]string{"ext/f.proto": "message.proto"}, links: map[string]string{"ws/alias": "../ext"}, cwd: "ws", args: []string{"-w", "--disable-symlinks", "alias/f.proto"}},
		{name: "write file below symlinked dir", files: map[string]string{"ext/f.proto": "message.proto"}, links: map[string]string{"ws/alias": "../ext"}, cwd: "ws", args: []string{"-w", "alias/f.proto"}},
		// Links into a skipped directory named by --path are formatted
		// whichever of them the walk reaches first.
		{name: "path names first link into skipped dir", files: skippedLinkFiles, links: skippedLinks, args: []string{"--exit-code", "--path", "aa"}},
		{name: "path names last link into skipped dir", files: skippedLinkFiles, links: skippedLinks, args: []string{"--exit-code", "--path", "zz"}},
		// Without --disable-symlinks output paths are written through
		// symlinks, as in buf.
		{name: "output file through symlink", files: outputLinkFiles, links: map[string]string{"out.proto": "other/x.proto"}, args: []string{"-o", "out.proto", "src"}},
		{name: "output dir through symlinked file", files: outputLinkFiles, links: map[string]string{"out/a.proto": "../other/x.proto"}, args: []string{"-o", "out", "src"}},
		{name: "output symlinked dir", files: outputLinkFiles, links: map[string]string{"out": "other"}, args: []string{"-o", "out", "src"}},
		{name: "output symlinked dir disabled", files: outputLinkFiles, links: map[string]string{"out": "other"}, args: []string{"--disable-symlinks", "-o", "out", "src"}},
		{name: "output dir through symlinked dir", files: outputLinkFiles, links: map[string]string{"out/sub": "../other"}, args: []string{"-o", "out", "src"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertFormatLikeBuf(t, tc)
		})
	}
}

// skippedLinkFiles holds an unformatted file in a directory skipped without
// a path, reached through two symlinks sorted before and after it.
var (
	skippedLinkFiles = map[string]string{"node_modules/a.proto": "message.proto", "other.proto": "service.golden"}
	skippedLinks     = map[string]string{"aa": "node_modules", "zz": "node_modules"}
)

// outputLinkFiles holds an input directory src and a file other/x.proto that
// output symlinks point to.
var outputLinkFiles = map[string]string{"src/a.proto": "message.proto", "src/sub/b.proto": "enum.proto", "other/x.proto": "service.golden"}

// Deviation 10: with --disable-symlinks an explicit path is refused when any
// directory on the way to the file is a symlink: below the working directory
// for a path inside it, from the filesystem root for a path outside it. buf
// refuses only a symlinked direct parent and otherwise formats, and with -w
// rewrites, the file outside the working directory. Each case first checks
// that buf still does so; when it stops, the deviation can be dropped.
//
// Cases use t.Chdir and therefore stay sequential.
func TestFormatDeviation10RefusesSymlinkedAncestors(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	files := map[string]string{"ext/sub/f.proto": "message.proto"}
	// elsewhere is a symlink outside the working directory ws.
	links := map[string]string{"ws/alias": "../ext", "elsewhere": "ext"}
	cases := []struct {
		name    string
		args    []string
		failure string
	}{
		{name: "write file", args: []string{"-w", "--disable-symlinks", "alias/sub/f.proto"}, failure: `Module "path: "alias/sub"" had no .proto files`},
		{name: "print file", args: []string{"--disable-symlinks", "alias/sub/f.proto"}, failure: `Module "path: "alias/sub"" had no .proto files`},
		{name: "absolute file", args: []string{"-w", "--disable-symlinks", rootPlaceholder + "/ws/alias/sub/f.proto"}, failure: `Module "path: "."" had no .proto files`},
		{name: "absolute file outside working directory", args: []string{"-w", "--disable-symlinks", rootPlaceholder + "/elsewhere/sub/f.proto"}, failure: `Module "path: "."" had no .proto files`},
		{name: "relative file outside working directory", args: []string{"-w", "--disable-symlinks", "../elsewhere/sub/f.proto"}, failure: `Module "path: "."" had no .proto files`},
		{name: "directory outside working directory", args: []string{"-w", "--disable-symlinks", rootPlaceholder + "/elsewhere/sub"}, failure: `Module "path: "."" had no .proto files`},
		{name: "directory", args: []string{"-w", "--disable-symlinks", "alias/sub"}, failure: `Module "path: "alias/sub"" had no .proto files`},
		{name: "path", args: []string{"-w", "--disable-symlinks", "--path", "alias/sub"}, failure: `Module "path: "."" had no .proto files`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tc := formatModeCase{name: c.name, files: files, links: links, cwd: "ws", args: c.args}
			untouched := snapshotTree(t, layoutFormatCase(t, tc))

			buf := runBufFormatCase(t, tc)
			require.Equal(t, api.ExitCodeOK, buf.code, "buf no longer formats through a symlinked ancestor; drop deviation 10: %s", buf.stderr)
			require.True(t, buf.stdout != "" || buf.tree["ext/sub/f.proto"] != untouched["ext/sub/f.proto"],
				"buf no longer formats through a symlinked ancestor; drop deviation 10")

			got := runEasypFormatCase(t, tc)
			assert.Equal(t, api.ExitCodeError, got.code)
			assert.Empty(t, got.stdout)
			assert.Equal(t, "Failure: "+c.failure+"\n", got.stderr)
			assert.Equal(t, untouched, got.tree, "files after the run")
		})
	}
}

// Deviation 10: with --disable-symlinks nothing is written through a
// symlink: an output file or a directory on the way to it that is a symlink
// refuses the run before anything is written. buf writes through such links.
// Each case first checks that buf still does so; when it stops, this part of
// the deviation can be dropped.
//
// Cases use t.Chdir and therefore stay sequential.
func TestFormatDeviation10RefusesSymlinkedOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	cases := []struct {
		name    string
		links   map[string]string
		args    []string
		failure string
	}{
		{
			name:    "output file",
			links:   map[string]string{"out.proto": "other/x.proto"},
			args:    []string{"--disable-symlinks", "-o", "out.proto", "src"},
			failure: `cannot write "out.proto" through a symlink with --disable-symlinks`,
		},
		{
			name:    "output file below symlinked dir",
			links:   map[string]string{"alias": "other"},
			args:    []string{"--disable-symlinks", "-o", "alias/new.proto", "src"},
			failure: `cannot write "alias/new.proto" through a symlink with --disable-symlinks`,
		},
		{
			name:    "output dir with symlinked file",
			links:   map[string]string{"out/a.proto": "../other/x.proto"},
			args:    []string{"--disable-symlinks", "-o", "out", "src"},
			failure: `cannot write "out/a.proto" through a symlink with --disable-symlinks`,
		},
		{
			name:    "symlinked intermediate output dir",
			links:   map[string]string{"out/sub": "../other"},
			args:    []string{"--disable-symlinks", "-o", "out", "src"},
			failure: `cannot write "out/sub/b.proto" through a symlink with --disable-symlinks`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tc := formatModeCase{name: c.name, files: outputLinkFiles, links: c.links, args: c.args}
			untouched := snapshotTree(t, layoutFormatCase(t, tc))

			buf := runBufFormatCase(t, tc)
			require.Equal(t, api.ExitCodeOK, buf.code, "buf no longer writes through output symlinks; drop this part of deviation 10: %s", buf.stderr)
			require.NotEqual(t, untouched, buf.tree, "buf no longer writes through output symlinks; drop this part of deviation 10")

			got := runEasypFormatCase(t, tc)
			assert.Equal(t, api.ExitCodeError, got.code)
			assert.Empty(t, got.stdout)
			assert.Equal(t, "Failure: "+c.failure+"\n", got.stderr)
			assert.Equal(t, untouched, got.tree, "files after the run")
		})
	}
}
