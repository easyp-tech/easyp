package path_helpers

import (
	"fmt"
	"io/fs"
	"path"
	"strings"
	"unicode/utf8"
)

// PathMatcher matches slash-separated policy-relative paths against literal
// files, literal directory subtrees, or portable glob patterns (*, ?, [], **).
type PathMatcher struct {
	pattern  string
	segments []string
	literal  bool
}

// NewPathMatcher compiles and validates a portable relative path or glob pattern.
func NewPathMatcher(pattern string) (PathMatcher, error) {
	if !utf8.ValidString(pattern) || strings.ContainsAny(pattern, "\\:\x00") || strings.HasPrefix(pattern, "/") {
		return PathMatcher{}, fmt.Errorf("expected a portable relative path pattern: %q", pattern)
	}
	if strings.Contains(pattern, "//") {
		return PathMatcher{}, fmt.Errorf("empty path segment in %q", pattern)
	}
	pattern = strings.TrimPrefix(pattern, "./")
	pattern = strings.TrimSuffix(pattern, "/")
	if pattern == "." || pattern == "" {
		pattern = "**"
	}
	segments := strings.Split(pattern, "/")
	for _, segment := range segments {
		if segment == "" || segment == "." || segment == ".." {
			return PathMatcher{}, fmt.Errorf("empty, dot, or traversing path segment in %q", pattern)
		}
		if segment == "**" {
			continue
		}
		if strings.Contains(segment, "**") {
			return PathMatcher{}, fmt.Errorf("** must be a complete path segment in %q", pattern)
		}
		_, err := path.Match(segment, "")
		if err != nil {
			return PathMatcher{}, fmt.Errorf("Match: %w", err)
		}
	}
	return PathMatcher{pattern: pattern, segments: segments, literal: !strings.ContainsAny(pattern, "*?[")}, nil
}

// Matches reports whether relativePath satisfies the compiled path or glob pattern.
func (m PathMatcher) Matches(relativePath string) bool {
	if !fs.ValidPath(relativePath) || strings.ContainsAny(relativePath, "\\:\x00") {
		return false
	}
	if m.literal {
		return relativePath == m.pattern || (!strings.HasSuffix(m.pattern, ".proto") && strings.HasPrefix(relativePath, m.pattern+"/"))
	}
	// Match complete segments. Dynamic programming bounds the work even when
	// several globstars can consume the same directories.
	segments := strings.Split(relativePath, "/")
	matched := make([]bool, len(segments)+1)
	matched[0] = true
	for _, pattern := range m.segments {
		next := make([]bool, len(matched))
		if pattern == "**" {
			next[0] = matched[0]
			for i := range segments {
				next[i+1] = matched[i+1] || next[i]
			}
		} else {
			for i, segment := range segments {
				// Syntax was validated at construction.
				ok, _ := path.Match(pattern, segment)
				next[i+1] = matched[i] && ok
			}
		}
		matched = next
	}
	return matched[len(segments)]
}
