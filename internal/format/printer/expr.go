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

// Port of protocompile experimental/ast/printer expr.go, path.go and
// type.go (Apache-2.0, Buf Technologies) at the reference commit, Legacy
// options fixed.

import (
	"github.com/easyp-tech/easyp/internal/format/syntax"
)

var (
	braceOpen  = []byte("{")
	braceClose = []byte("}")
)

func (p *printer) printExpr(e *syntax.Expr, gap gapStyle) {
	if e == nil {
		return
	}
	switch e.Kind {
	case syntax.ExprLiteral:
		if e.IsCompound() {
			p.printCompoundString(e)
		} else {
			p.printToken(e.Tok, gap)
		}
	case syntax.ExprPath:
		p.printPath(e.Path, gap)
	case syntax.ExprPrefixed:
		p.printPrefixed(e, gap)
	case syntax.ExprRange:
		p.printExpr(e.X, gap)
		p.printToken(e.Tok, gapSpace)
		p.printExpr(e.Y, gapSpace)
	case syntax.ExprArray:
		p.printArray(e, gap)
	case syntax.ExprDict:
		p.printDict(e, gap)
	case syntax.ExprField:
		p.printExprField(e, gap, false)
	}
}

// printCompoundString prints adjacent strings each on its own line,
// indented under an assignment.
func (p *printer) printCompoundString(e *syntax.Expr) {
	openTok, closeTok := e.Tok, e.Last
	slots := p.tr.scope(openTok)
	var parts []int
	for i := openTok + 1; i < closeTok; i++ {
		if !p.f.IsComment(i) {
			parts = append(parts, i)
		}
	}

	// Comments between parts are on their own lines and stay `//`. A
	// source-vertical compound keeps trailing block comments next to their
	// part; a source-flat one, broken out here, moves them to their own
	// line. Interior block comments are never paired with a part.
	srcVertical := p.f.Line(openTok) != p.f.Line(closeTok)
	indented := p.ctx.indentExpr
	restore := p.ctx.with(
		lineToBlock(false),
		trailingBlockOnNewLine(!srcVertical),
		pairLeadingBlock(false),
	)
	defer restore()

	printParts := func() {
		p.printToken(openTok, gapNewline)
		for i, part := range parts {
			p.emitTriviaSlot(slots, i)
			p.printToken(part, gapNewline)
		}
		p.emitRemainingTrivia(slots, len(parts))

		p.appendPending(p.tr.leading(closeTok))
		p.emitTrivia(gapNewline)
		p.w.text(p.f.Text(closeTok))
		// The last part's trailing comments follow the caller's policy: a
		// `//` there would eat the `;` or `]` after it.
		restore()
		p.emitTrailing(p.tr.trailing(closeTok))
	}
	if indented {
		p.indent(printParts)
	} else {
		printParts()
	}
}

// printFlatCompoundString prints adjacent strings on one line, one space
// apart: the flat form of printCompoundString's line breaks. It is used for
// import paths, which buf breaks across lines (deviation 9). Comments
// between the parts stay inline, `//` ones rewritten as block comments.
func (p *printer) printFlatCompoundString(e *syntax.Expr) {
	openTok, closeTok := e.Tok, e.Last
	slots := p.tr.scope(openTok)
	restore := p.ctx.with(lineToBlock(true), trailingBlockOnNewLine(false), pairLeadingBlock(false))
	p.printToken(openTok, gapSpace)
	part := 0
	for i := openTok + 1; i < closeTok; i++ {
		if p.f.IsComment(i) {
			continue
		}
		p.emitTriviaSlot(slots, part)
		p.printToken(i, gapSpace)
		part++
	}
	p.emitRemainingTrivia(slots, part)
	p.appendPending(p.tr.leading(closeTok))
	p.emitTrivia(gapSpace)
	p.w.text(p.f.Text(closeTok))
	// The last part's trailing comments follow the caller's policy.
	restore()
	p.emitTrailing(p.tr.trailing(closeTok))
}

func (p *printer) printPrefixed(e *syntax.Expr, gap gapStyle) {
	p.printToken(e.Tok, gap)
	// `-32` stays glued unless a comment precedes the operand.
	valueGap := gapNone
	if first := e.X.FirstToken(); first >= 0 && hasComment(p.tr.leading(first)) {
		valueGap = gapSpace
	}
	p.printExpr(e.X, valueGap)
}

// literalShouldBreak applies LayoutStrict to a literal scope: broken iff it
// has two or more elements, or one that is itself a message or array
// literal.
func literalShouldBreak(count int, values []*syntax.Expr) bool {
	if count >= 2 {
		return true
	}
	for _, v := range values {
		if v != nil && (v.Kind == syntax.ExprDict || v.Kind == syntax.ExprArray) {
			return true
		}
	}
	return false
}

// closeTrailingMods returns the context for a literal's close bracket: a
// trailing comment on it follows the enclosing scope's rewrite policy, and
// pairs with the bracket when that policy rewrites.
func closeTrailingMods(outerLineToBlock bool) []modifier {
	mods := []modifier{lineToBlock(outerLineToBlock)}
	if outerLineToBlock {
		mods = append(mods, trailingBlockOnNewLine(false))
	}
	return mods
}

func (p *printer) printArray(e *syntax.Expr, gap gapStyle) {
	if e.Close < 0 {
		return
	}
	outerLineToBlock := p.ctx.lineToBlock
	defer p.ctx.with(lineToBlock(false), indentExpr(false))()

	openTok, closeTok := e.Tok, e.Close
	slots := p.tr.scope(openTok)
	n := len(e.Elems)
	hasComments := slots.hasComments() || p.scopeHasAttachedComments(openTok)

	if n == 0 && !hasComments {
		p.printToken(openTok, gap)
		restoreClose := p.ctx.with(closeTrailingMods(outerLineToBlock)...)
		p.printToken(closeTok, gapNone)
		restoreClose()
		return
	}

	values := make([]*syntax.Expr, n)
	for i := range e.Elems {
		values[i] = &e.Elems[i]
	}
	if !hasComments && !literalShouldBreak(n, values) {
		p.printToken(openTok, gap)
		p.group(func() {
			p.indent(func() {
				p.softbreak()
				for i := range e.Elems {
					p.emitTriviaSlot(slots, i)
					elemGap := gapNone
					if i > 0 {
						p.printToken(e.Seps[i-1], gapNone)
						elemGap = gapSoftline
					}
					p.printExpr(&e.Elems[i], elemGap)
				}
				p.emitTriviaSlot(slots, n)
			})
			p.softbreak()
		})
		restoreClose := p.ctx.with(closeTrailingMods(outerLineToBlock)...)
		p.printToken(closeTok, gapNone)
		restoreClose()
		return
	}

	closeComments := p.extractCloseComments(closeTok)
	defer p.ctx.with(trailingBlockOnNewLine(true), pairLeadingBlock(true))()

	// Only the first trailing comment of `[` stays inline with it; the
	// rest go inside the indentation, where a reparse puts them.
	openTrailing := p.printTokenSplitTrailing(openTok, gap)
	inlineTrailing, indentedTrailing := splitAfterFirstComment(openTrailing)
	openRestore := p.ctx.with(trailingBlockOnNewLine(false))
	p.emitTrailing(inlineTrailing)
	openRestore()
	p.indent(func() {
		p.emitTrailing(indentedTrailing)
		for i := range e.Elems {
			// The comma ends the previous element; a block comment
			// trailing it stays on its line.
			if i > 0 {
				restore := p.ctx.with(trailingBlockOnNewLine(false))
				p.printToken(e.Seps[i-1], gapInline)
				restore()
			}
			p.emitTriviaSlot(slots, i)
			elemGap := gapNewline
			if i > 0 && slots.hasBlankBefore(i) {
				elemGap = gapBlankline
			}
			restore := p.ctx.with(pathInValueContext(true))
			p.printExpr(&e.Elems[i], elemGap)
			restore()
		}
		p.emitTriviaSlot(slots, n)
		p.emitCloseTrivia(closeComments, slots.hasBlankBeforeClose())
	})

	restoreClose := p.ctx.with(closeTrailingMods(outerLineToBlock)...)
	p.emitCloseTok(closeTok, p.f.Text(closeTok), closeComments)
	restoreClose()
}

func (p *printer) printDict(e *syntax.Expr, gap gapStyle) {
	outerLineToBlock := p.ctx.lineToBlock
	defer p.ctx.with(lineToBlock(false), indentExpr(false))()

	openTok, closeTok := e.Tok, e.Close
	// `<...>` prints as `{...}`; an unclosed `{` keeps its zero-length
	// close. An unclosed `<` is not fused: like protocompile, it is its own
	// close token and prints as is.
	openText, closeText := braceOpen, braceClose
	switch {
	case closeTok < 0:
		closeTok = openTok
		openText, closeText = p.f.Text(openTok), p.f.Text(openTok)
	case !p.f.Is(openTok, "<"):
		closeText = p.f.Text(closeTok)
	}
	slots := p.tr.scope(openTok)
	n := len(e.Elems)
	hasComments := slots.hasComments() || p.scopeHasAttachedComments(openTok)

	if n == 0 && !hasComments {
		p.printTokenAs(openTok, gap, openText)
		restoreClose := p.ctx.with(closeTrailingMods(outerLineToBlock)...)
		p.printTokenAs(closeTok, gapNone, closeText)
		restoreClose()
		return
	}

	values := make([]*syntax.Expr, n)
	for i := range e.Elems {
		values[i] = e.Elems[i].Y
	}
	if !hasComments && !literalShouldBreak(n, values) {
		// Fields have no separator: the softline suffices.
		p.printTokenAs(openTok, gap, openText)
		p.group(func() {
			p.indent(func() {
				p.softbreak()
				for i := range e.Elems {
					p.emitTriviaSlot(slots, i)
					fieldGap := gapNone
					if i > 0 {
						fieldGap = gapSoftline
					}
					p.printExprField(&e.Elems[i], fieldGap, true)
					p.emitCommaTrivia(e.Seps[i])
				}
				p.emitTriviaSlot(slots, n)
			})
			p.softbreak()
		})
		restoreClose := p.ctx.with(closeTrailingMods(outerLineToBlock)...)
		p.printTokenAs(closeTok, gapNone, closeText)
		restoreClose()
		return
	}

	closeComments := p.extractCloseComments(closeTok)
	// Leading block comments are not paired with dict fields.
	defer p.ctx.with(trailingBlockOnNewLine(true), pairLeadingBlock(false))()

	// Trailing comments of the open brace move inside the indentation.
	openTrailing := p.extractOpenTrailing(openTok)
	if len(openTrailing) > 0 {
		p.appendPending(p.tr.leading(openTok))
		p.emitTrivia(gap)
		p.w.text(openText)
	} else {
		p.printTokenAs(openTok, gap, openText)
	}
	p.indent(func() {
		if len(openTrailing) > 0 {
			p.appendPending(openTrailing)
			p.emitTrivia(gapNewline)
		}
		for i := range e.Elems {
			p.emitTriviaSlot(slots, i)
			fieldGap := gapNewline
			if i > 0 && (slots.hasBlankBefore(i) || p.sourceBlankLineBetween(&e.Elems[i-1], &e.Elems[i])) {
				fieldGap = gapBlankline
			}
			// Trailing `//` comments of a field are rewritten only when
			// its value ends with a bracket, for the value and for the
			// elided separator after it.
			field := &e.Elems[i]
			rewrite := field.Y != nil && (field.Y.Kind == syntax.ExprArray || field.Y.Kind == syntax.ExprDict)
			fieldRestore := func() {}
			if rewrite {
				fieldRestore = p.ctx.with(lineToBlock(true))
			}
			p.printExprField(field, fieldGap, true)
			var commaMods []modifier
			if rewrite {
				commaMods = append(commaMods, lineToBlock(true), trailingBlockOnNewLine(false))
			}
			p.emitCommaTrivia(e.Seps[i], commaMods...)
			fieldRestore()
		}
		p.emitTriviaSlot(slots, n)
		switch {
		case len(closeComments) > 0:
			p.emitCloseComments(closeComments, slots.hasBlankBeforeClose())
		case p.pendingHasComments():
			// No blank line kept: with separators elided a reparse could
			// not reslot it.
			p.emitTrivia(gapNewline)
		}
	})

	restoreClose := p.ctx.with(closeTrailingMods(outerLineToBlock)...)
	p.emitCloseTok(closeTok, closeText, closeComments)
	restoreClose()
}

// sourceBlankLineBetween reports whether the source has a blank line (two
// line breaks with only spaces and tabs between them) between two dict
// fields (sourceBlankLineBetweenFields).
func (p *printer) sourceBlankLineBetween(prev, curr *syntax.Expr) bool {
	last, first := exprLast(prev), curr.First()
	if last < 0 || first < 0 {
		return false
	}
	afterNewline := false
	for _, b := range p.f.Between(last, first) {
		switch b {
		case '\n':
			if afterNewline {
				return true
			}
			afterNewline = true
		case ' ', '\t':
		default:
			afterNewline = false
		}
	}
	return false
}

// exprLast returns the last token of an expression, -1 if unknown.
func exprLast(e *syntax.Expr) int {
	if e == nil {
		return -1
	}
	switch e.Kind {
	case syntax.ExprRange:
		return exprLast(e.Y)
	case syntax.ExprField:
		if e.Y != nil {
			return exprLast(e.Y)
		}
		if e.Tok >= 0 {
			return e.Tok
		}
		return exprLast(e.X)
	}
	return e.LastToken()
}

// printExprField prints a `key: value` or `key = value` expression. inDict
// is set for the fields of a message literal, where an `=` is spaced on both
// sides (deviation 8); elsewhere, as in an array of a broken file, it is
// printed like buf: `a= 1`.
func (p *printer) printExprField(e *syntax.Expr, gap gapStyle, inDict bool) {
	first := true
	if e.X != nil {
		p.printExpr(e.X, gap)
		first = false
	}
	switch {
	case e.Tok >= 0:
		// A comment rendering as `*/` before the colon needs a space. In a
		// message literal an `=` is spaced on both sides like everywhere
		// else (deviation 8: buf prints `a= 1`).
		colonGap := gapInline
		if hasComment(p.tr.leading(e.Tok)) || (inDict && p.f.Is(e.Tok, "=")) {
			colonGap = gapSpace
		}
		if e.X != nil {
			if keyTok := e.X.LastToken(); keyTok >= 0 && hasComment(p.tr.trailing(keyTok)) {
				colonGap = gapSpace
			}
		}
		p.printToken(e.Tok, colonGap)
	case e.X != nil && e.Y != nil:
		// The colon is inserted when missing: `e []` prints as `e: []`.
		p.w.textString(":")
	}
	if e.Y != nil {
		valueGap := gapSpace
		if first {
			valueGap = gap
		}
		restore := p.ctx.with(indentExpr(true), pathInValueContext(true))
		p.printExpr(e.Y, valueGap)
		restore()
	}
}

// printPath prints a path such as `foo.bar` or `(custom.option).x`.
// Components are bound tightly, so a trailing `//` comment on one would eat
// the next: it becomes a block comment. A path printed as a value lets a
// trailing block comment on its last token follow the enclosing scope.
func (p *printer) printPath(path syntax.Path, gap gapStyle) {
	if path.IsZero() {
		return
	}
	if p.ctx.pathInValueContext {
		defer p.ctx.with(lineToBlock(true), pathInValueContext(false))()
	} else {
		defer p.ctx.with(lineToBlock(true), trailingBlockOnNewLine(false))()
	}

	first := true
	for _, pc := range path.Components {
		// The first separator takes the caller's gap (a fully qualified
		// name after a keyword); the rest are tight.
		sepGap := gapPreserve
		if first && pc.Sep >= 0 {
			sepGap = gap
		}
		if pc.Sep >= 0 {
			p.printToken(pc.Sep, sepGap)
		}
		if pc.Name < 0 {
			continue
		}
		componentGap := gapPreserve
		if first && pc.Sep < 0 {
			componentGap = gap
		}
		first = false
		if pc.Ext == nil || pc.Ext.IsZero() {
			// Like protocompile, an empty `()` is no extension
			// component: only its open paren is printed.
			p.printToken(pc.Name, componentGap)
			continue
		}
		// An extension component `(foo.bar)`: the parentheses are a scope,
		// and trailing comments of `(` go through the interior's leading
		// trivia, as on a reparse.
		slots := p.tr.scope(pc.Name)
		openTrailing := p.printTokenSplitTrailing(pc.Name, componentGap)
		p.appendPending(openTrailing)
		p.emitTriviaSlot(slots, 0)
		p.printPath(*pc.Ext, gapPreserveTight)
		p.emitTriviaSlot(slots, 1)
		p.printToken(pc.Close, gapPreserve)
	}
}

func (p *printer) printType(t *syntax.Type, gap gapStyle) {
	if t == nil {
		return
	}
	switch t.Kind {
	case syntax.TypePath:
		p.printPath(t.Path, gap)
	case syntax.TypePrefixed:
		p.printToken(t.Prefix, gap)
		p.printType(t.Inner, gapSpace)
	case syntax.TypeGeneric:
		p.printPath(t.Path, gap)
		args := t.Args
		slots := p.tr.scope(args.Open)
		p.printToken(args.Open, gapPreserve)
		for i := range args.Types {
			p.emitTriviaSlot(slots, i)
			argGap := gapPreserve
			if i > 0 {
				p.printToken(args.Commas[i-1], gapInline)
				argGap = gapSpace
			}
			p.printType(&args.Types[i], argGap)
		}
		p.emitRemainingTrivia(slots, len(args.Types))
		// An unclosed `<` is its own close token, like protocompile's
		// unfused angle brackets.
		closeTok := args.Close
		if closeTok < 0 {
			closeTok = args.Open
		}
		p.printToken(closeTok, gapPreserve)
	}
}
