package rules

import (
	"strings"
	"unicode"
)

// Naming helpers for the lint rules.
//
// Word boundaries:
//   - '.', '-', '_' and ASCII whitespace separate words and are not kept;
//   - an upper-case letter starts a new word right after a lower-case letter
//     (fooBar -> foo_bar) and when it is followed by a lower-case letter after
//     an acronym (HTTPServer -> http_server);
//   - digits never start a new word (foo2bar stays a single word).

func isWordSeparator(r rune) bool {
	switch r {
	case '.', '-', '_', ' ', '\t', '\n', '\r':
		return true
	}
	return false
}

// toPascalCase removes separators and upper-cases the first letter of every
// word. Letters that are already upper-case are left as they are.
func toPascalCase(s string) string {
	var out strings.Builder
	out.Grow(len(s))
	wordStart := true
	for _, r := range strings.TrimSpace(s) {
		if isWordSeparator(r) {
			wordStart = true
			continue
		}
		if wordStart || unicode.IsUpper(r) {
			out.WriteRune(unicode.ToUpper(r))
		} else {
			out.WriteRune(unicode.ToLower(r))
		}
		wordStart = false
	}
	return out.String()
}

func toLowerSnakeCase(s string) string { return strings.ToLower(joinWithUnderscores(s)) }

func toUpperSnakeCase(s string) string { return strings.ToUpper(joinWithUnderscores(s)) }

// joinWithUnderscores keeps the letters as they are, turns every run of
// separators into a single '_' and puts '_' in front of an upper-case letter
// that starts a new word.
func joinWithUnderscores(s string) string {
	runes := []rune(strings.TrimFunc(s, isWordSeparator))
	var out strings.Builder
	out.Grow(len(runes) + len(runes)/4)
	afterUnderscore := false
	for i, r := range runes {
		if isWordSeparator(r) {
			if !afterUnderscore {
				out.WriteByte('_')
				afterUnderscore = true
			}
			continue
		}
		if i > 0 && !afterUnderscore && startsNewWord(runes, i) {
			out.WriteByte('_')
		}
		out.WriteRune(r)
		afterUnderscore = false
	}
	return out.String()
}

// startsNewWord reports whether the letter at runes[i] (i > 0) opens a new word.
func startsNewWord(runes []rune, i int) bool {
	if !unicode.IsUpper(runes[i]) {
		return false
	}
	if unicode.IsLower(runes[i-1]) {
		return true
	}
	if i+1 == len(runes) {
		return false
	}
	next := runes[i+1]
	return !unicode.IsUpper(next) && !unicode.IsDigit(next) && !isWordSeparator(next)
}
