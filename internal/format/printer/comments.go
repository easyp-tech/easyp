// Copyright 2020-2026 Buf Technologies, Inc.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//
// Modified for EasyP: see the port note below.

package printer

// Comment emission is a port of protocompile experimental/ast/printer
// printer.go (Apache-2.0, Buf Technologies) at the reference commit with the
// Legacy options fixed: RewriteTrailingLineCommentsToBlock,
// NormalizeBlockComments, TrailingBlockCommentsOnNewLine and
// PairLeadingBlockComments are always on.

import (
	"bytes"
	"strings"
)

// gapStyle is the whitespace intent before a token.
type gapStyle uint8

const (
	_ gapStyle = iota
	gapNone
	gapSpace
	gapNewline
	// gapSoftline is a space in a flat group and a line break otherwise.
	gapSoftline
	gapBlankline
	// gapInline is gapNone without comments; comments get a space before
	// the first and nothing after the last, keeping punctuation such as `;`
	// on the line.
	gapInline
	// gapPreserve is gapNone but keeps the source's spacing around comments.
	gapPreserve
	// gapPreserveTight is gapPreserve without the inherited space before the
	// first comment.
	gapPreserveTight
)

// context carries the formatting behaviors of the construct being printed
// (protocompile context.go).
type context struct {
	// lineToBlock rewrites trailing `//` comments to `/* */` where code
	// follows on the same line.
	lineToBlock bool
	// indentExpr indents the parts of a compound string after `=` or `:`.
	indentExpr bool
	// trailingBlockOnNewLine puts trailing block comments on their own line
	// in a scope printed one element per line.
	trailingBlockOnNewLine bool
	// pairLeadingBlock keeps a leading block comment on its element's line.
	pairLeadingBlock bool
	// pathInValueContext marks a path printed as a value, whose final
	// trailing block comment follows the enclosing scope's policy.
	pathInValueContext bool
}

// modifier changes one context field.
type modifier func(*context)

func lineToBlock(v bool) modifier { return func(c *context) { c.lineToBlock = v } }
func indentExpr(v bool) modifier  { return func(c *context) { c.indentExpr = v } }
func trailingBlockOnNewLine(v bool) modifier {
	return func(c *context) { c.trailingBlockOnNewLine = v }
}
func pairLeadingBlock(v bool) modifier   { return func(c *context) { c.pairLeadingBlock = v } }
func pathInValueContext(v bool) modifier { return func(c *context) { c.pathInValueContext = v } }

// with applies modifiers and returns a function restoring the previous
// context; the restorer may be called more than once.
func (c *context) with(modifiers ...modifier) func() {
	saved := *c
	for _, m := range modifiers {
		m(c)
	}
	return func() { *c = saved }
}

func (p *printer) emitGap(gap gapStyle) {
	switch gap {
	case gapSpace:
		p.w.space()
	case gapNewline:
		p.w.newline(1)
	case gapSoftline:
		if p.flat {
			p.w.space()
		} else {
			p.w.newline(1)
		}
	case gapBlankline:
		p.w.newline(2)
	case gapNone, gapInline, gapPreserve, gapPreserveTight:
	}
}

// commentGap returns the gap between comments.
func commentGap(contextGap gapStyle, isLine bool, blankRun int) gapStyle {
	if blankRun >= 2 {
		return gapBlankline
	}
	if isLine {
		return gapNewline
	}
	return contextGap
}

func (p *printer) appendPending(items []item) {
	p.pending = append(p.pending, items...)
}

func (p *printer) pendingHasComments() bool { return hasComment(p.pending) }

func isLineComment(text []byte) bool { return bytes.HasPrefix(text, []byte("//")) }

// emitTrivia flushes the pending trivia before a token printed with gap:
// comments get canonical spacing, whitespace is dropped.
func (p *printer) emitTrivia(gap gapStyle) {
	afterGap := gapSoftline
	switch gap {
	case gapSpace:
		afterGap = gapSpace
	case gapPreserve, gapPreserveTight, gapInline:
		afterGap = gapNone
	}
	firstGap := gap
	if gap == gapInline {
		firstGap = gapSpace
	}
	inheritGap := func(base gapStyle, hasSpace bool) gapStyle {
		if (gap == gapPreserve || gap == gapPreserveTight) && hasSpace {
			return gapSpace
		}
		return base
	}
	// Comments inline after code reparse as trailing, so they must be
	// emitted the way emitTrailing does.
	inlineAfterCode := gap == gapSpace || gap == gapInline ||
		gap == gapPreserve || gap == gapPreserveTight

	hasComment := false
	prevIsLine := false
	newlineRun := 0
	hasNonNewlineSpace := false
	preCommentNewline := false
	for _, it := range p.pending {
		if it.isSpace() {
			if it.isNewline() {
				newlineRun++
				if !hasComment {
					preCommentNewline = true
				}
			} else {
				hasNonNewlineSpace = true
			}
			continue
		}
		if it.unrec {
			continue
		}

		hadSpace := hasNonNewlineSpace || newlineRun > 0
		fg := inheritGap(firstGap, hadSpace)
		ag := inheritGap(afterGap, hadSpace)
		if gap == gapPreserveTight && !hasComment {
			fg = firstGap
		}
		isLine := isLineComment(it.text)
		forceSpace := isLine && inlineAfterCode && gap != gapPreserveTight
		if forceSpace && !hasComment && fg != gapSpace {
			fg = gapSpace
		}
		gapRun := newlineRun
		if inlineAfterCode {
			gapRun = 0
		}
		if !hasComment {
			p.emitGap(fg)
		} else {
			g := commentGap(ag, prevIsLine, gapRun)
			if forceSpace && g == gapNone {
				g = gapSpace
			}
			p.emitGap(g)
		}

		hasNonNewlineSpace = false
		newlineRun = 0
		if isLine && inlineAfterCode {
			p.w.textString(lineCommentToBlock(it.text))
			isLine = false
		} else {
			p.emitComment(it.text)
		}
		hasComment = true
		prevIsLine = isLine
	}
	p.pending = p.pending[:0]

	if !hasComment {
		p.emitGap(gap)
		return
	}
	if gap == gapNewline && !prevIsLine && newlineRun == 0 && preCommentNewline && p.ctx.pairLeadingBlock {
		p.emitGap(gapSpace)
		return
	}
	finalRun := newlineRun
	if inlineAfterCode {
		finalRun = 0
	}
	finalGap := commentGap(inheritGap(afterGap, hasNonNewlineSpace), prevIsLine, finalRun)
	if gap == gapNewline && !prevIsLine && newlineRun >= 1 && finalGap == gapSpace {
		finalGap = gapNewline
	}
	p.emitGap(finalGap)
}

// emitTrailing emits the trailing comments of a token.
func (p *printer) emitTrailing(trailing []item) {
	for _, it := range trailing {
		if it.isSpace() || it.unrec {
			continue
		}
		isLine := isLineComment(it.text)
		if !isLine && p.ctx.trailingBlockOnNewLine {
			p.w.newline(1)
		} else {
			p.w.space()
		}
		switch {
		case isLine && p.ctx.lineToBlock:
			p.w.textString(lineCommentToBlock(it.text))
		case isLine:
			// A `//` comment consumes the rest of its line.
			p.emitComment(it.text)
			p.w.newline(1)
		default:
			p.emitComment(it.text)
		}
	}
}

// lineCommentToBlock rewrites `// x` as `/* x */`, escaping `*/` in the body.
func lineCommentToBlock(text []byte) string {
	body := strings.TrimPrefix(strings.TrimRight(string(text), " \t"), "//")
	body = strings.ReplaceAll(body, "*/", "* /")
	return "/*" + body + " */"
}

// emitComment emits a comment without trailing spaces and tabs.
func (p *printer) emitComment(text []byte) {
	text = bytes.TrimRight(text, " \t")
	if bytes.HasPrefix(text, []byte("/*")) {
		p.emitBlockComment(string(text))
		return
	}
	p.w.text(text)
}

// emitBlockComment emits a block comment line by line so each line gets the
// current indentation. A multi-line comment is normalized: when every
// interior line starts with the punctuation character of the first one, the
// lines are re-emitted as " " + trimmed line (closing with " */" for `*`);
// otherwise the lines are unindented by their common visual indentation
// (tabs to 8 columns) and prefixed with three spaces.
func (p *printer) emitBlockComment(text string) {
	lines := strings.Split(text, "\n")
	if len(lines) <= 1 {
		p.w.textString(text)
		return
	}

	lastTrimmed := strings.TrimLeft(lines[len(lines)-1], " \t")
	standaloneClose := strings.HasPrefix(lastTrimmed, "*/") && strings.TrimRight(lastTrimmed, " \t") == "*/"

	minIndent := -1
	var prefix byte
	seeded := false
	for _, line := range lines[1:] {
		trimmed := strings.TrimLeft(line, " \t")
		if trimmed == "*/" {
			continue
		}
		if trimmed != "" {
			indent := visualIndent(line)
			if minIndent < 0 || indent < minIndent {
				minIndent = indent
			}
		}
		var ch byte
		if trimmed != "" && isCommentPrefix(trimmed[0]) {
			ch = trimmed[0]
		}
		if !seeded {
			prefix = ch
			seeded = true
		} else if ch != prefix {
			prefix = 0
		}
	}
	minIndent = max(minIndent, 0)

	p.w.textString(strings.TrimRight(lines[0], " \t"))
	end := len(lines) - 1
	if !standaloneClose {
		end = len(lines)
	}
	pendingNewlines := 0
	for _, line := range lines[1:end] {
		pendingNewlines++
		trimmed := strings.TrimLeft(line, " \t")
		if trimmed == "" {
			continue
		}
		var content string
		if prefix != 0 {
			content = " " + strings.TrimRight(trimmed, " \t")
		} else {
			line = strings.TrimRight(unindent(line, minIndent), " \t")
			if line == "" {
				continue
			}
			content = "   " + line
		}
		p.w.newline(pendingNewlines)
		p.w.textString(content)
		pendingNewlines = 0
	}
	if standaloneClose {
		p.w.newline(pendingNewlines + 1)
		if prefix == '*' {
			p.w.textString(" */")
		} else {
			p.w.textString("*/")
		}
	}
}

// isCommentPrefix reports whether ch is printable ASCII punctuation.
func isCommentPrefix(ch byte) bool {
	return ch >= '!' && ch <= '~' &&
		(ch < 'a' || ch > 'z') && (ch < 'A' || ch > 'Z') && (ch < '0' || ch > '9')
}

// visualIndent returns the indentation width of line with 8-column tabs.
func visualIndent(line string) int {
	indent := 0
	for _, r := range line {
		switch r {
		case ' ':
			indent++
		case '\t':
			indent += 8 - indent%8
		default:
			return indent
		}
	}
	return indent
}

// unindent removes up to n visual columns of leading whitespace.
func unindent(line string, n int) string {
	pos := 0
	for i, r := range line {
		if pos == n {
			return line[i:]
		}
		if pos > n {
			return strings.Repeat(" ", pos-n) + line[i:]
		}
		switch r {
		case ' ':
			pos++
		case '\t':
			pos += 8 - pos%8
		default:
			return line[i:]
		}
	}
	return ""
}
