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

// Port of protocompile experimental/ast/printer decl.go (Apache-2.0, Buf
// Technologies) at the reference commit, Legacy options fixed: literal
// layout is LayoutStrict and trailing `//` comments are rewritten to block
// comments.

import (
	"github.com/easyp-tech/easyp/internal/format/syntax"
)

func (p *printer) printSyntax(h *syntax.Header, gap gapStyle) {
	p.printToken(h.Keyword, gap)
	p.printToken(h.Eq, gapSpace)
	p.printExpr(h.Value, gapSpace)
	p.printCompactOptions(h.Options)
	p.printToken(h.Semi, gapInline)
}

func (p *printer) printPackage(h *syntax.Header, gap gapStyle) {
	p.printToken(h.Keyword, gap)
	p.printPath(h.Name, gapSpace)
	p.printCompactOptions(h.Options)
	p.printToken(h.Semi, gapInline)
}

func (p *printer) printImport(h *syntax.Header, gap gapStyle) {
	p.printToken(h.Keyword, gap)
	for _, m := range h.Modifiers {
		p.printToken(m, gapSpace)
	}
	if v := h.Value; v != nil && v.Kind == syntax.ExprLiteral && v.IsCompound() {
		// Deviation 9: buf breaks a compound path across lines.
		p.printFlatCompoundString(v)
	} else {
		p.printExpr(h.Value, gapSpace)
	}
	p.printCompactOptions(h.Options)
	p.printToken(h.Semi, gapInline)
}

func (p *printer) printRange(h *syntax.Header, gap gapStyle) {
	p.printToken(h.Keyword, gap)
	for i := range h.Ranges {
		if i > 0 {
			p.printToken(h.RangeCommas[i-1], gapInline)
		}
		p.printExpr(&h.Ranges[i], gapSpace)
	}
	p.printCompactOptions(h.Options)
	p.printToken(h.Semi, gapInline)
}

// printDefPrefixes prints the modifiers before a definition keyword and
// returns the gap for the keyword.
func (p *printer) printDefPrefixes(prefixes []int, gap gapStyle) gapStyle {
	for _, i := range prefixes {
		p.printToken(i, gap)
		gap = gapSpace
	}
	return gap
}

// printDef prints a definition by its classification, like protocompile's
// printDef: each kind prints only the parts that kind has, so the parts a
// broken definition has in excess (a field's body, a message's value) are
// not printed.
func (p *printer) printDef(h *syntax.Header, body *syntax.Body, gap gapStyle) {
	switch h.Def {
	case syntax.DefOption:
		p.printToken(h.Keyword, gap)
		p.printPath(h.Name, gapSpace)
		if h.Eq >= 0 {
			p.printToken(h.Eq, gapSpace)
			// The `;` follows the value on the same line, so trailing
			// `//` comments become block comments.
			restore := p.ctx.with(lineToBlock(true), indentExpr(true))
			p.printExpr(h.Value, gapSpace)
			restore()
		}
		p.printToken(h.Semi, gapInline)
	case syntax.DefMessage, syntax.DefEnum, syntax.DefService, syntax.DefOneof, syntax.DefExtend:
		gap = p.printDefPrefixes(h.Prefixes, gap)
		p.printToken(h.Keyword, gap)
		p.printPath(h.Name, gapSpace)
		p.printBody(body)
	case syntax.DefGroup:
		gap = p.printDefPrefixes(h.Prefixes, gap)
		p.printToken(h.Keyword, gap)
		p.printPath(h.Name, gapSpace)
		if h.Eq >= 0 {
			p.printToken(h.Eq, gapSpace)
			p.printExpr(h.Value, gapSpace)
		}
		p.printCompactOptions(h.Options)
		p.printBody(body)
	case syntax.DefField:
		p.printType(h.Type, gap)
		p.printPath(h.Name, gapSpace)
		if h.Eq >= 0 {
			p.printToken(h.Eq, gapSpace)
			p.printExpr(h.Value, gapSpace)
		}
		p.printCompactOptions(h.Options)
		p.printToken(h.Semi, gapInline)
	case syntax.DefEnumValue:
		p.printPath(h.Name, gap)
		if h.Eq >= 0 {
			p.printToken(h.Eq, gapSpace)
			p.printExpr(h.Value, gapSpace)
		}
		p.printCompactOptions(h.Options)
		p.printToken(h.Semi, gapInline)
	case syntax.DefMethod:
		p.printToken(h.Keyword, gap)
		p.printPath(h.Name, gapSpace)
		p.printSignature(h)
		p.printBodyOrSemi(h, body)
	case syntax.DefInvalid:
		// printInvalidDef
		p.printType(h.Type, gap)
		p.printPath(h.Name, gapSpace)
		p.printSignature(h)
		if h.Eq >= 0 {
			p.printToken(h.Eq, gapSpace)
			p.printExpr(h.Value, gapSpace)
		}
		p.printCompactOptions(h.Options)
		p.printBodyOrSemi(h, body)
	}
}

func (p *printer) printBody(body *syntax.Body) {
	if body != nil {
		p.body(body)
	}
}

func (p *printer) printBodyOrSemi(h *syntax.Header, body *syntax.Body) {
	if body != nil {
		p.body(body)
		return
	}
	p.printToken(h.Semi, gapInline)
}

// printSignature prints an rpc signature; a list written without
// parentheses is not printed.
func (p *printer) printSignature(h *syntax.Header) {
	if h.Inputs != nil && h.Inputs.Open >= 0 {
		p.printSignatureList(h.Inputs, gapPreserve)
	}
	if h.Returns >= 0 {
		p.printToken(h.Returns, gapSpace)
		if h.Outputs != nil && h.Outputs.Open >= 0 {
			p.printSignatureList(h.Outputs, gapSpace)
		}
	}
}

// printSignatureList prints one bracketed type list of an rpc signature.
// Bracket trivia stays outside the group so a comment's forced line break
// cannot break it.
func (p *printer) printSignatureList(list *syntax.TypeList, openGap gapStyle) {
	slots := p.tr.scope(list.Open)
	p.printToken(list.Open, openGap)
	var closeTrailing []item
	p.group(func() {
		p.indent(func() {
			p.softbreak()
			p.printTypeListContents(list, slots)
			p.softbreak()
		})
		closeTrailing = p.printTokenSplitTrailing(list.Close, gapPreserve)
	})
	p.emitTrailing(closeTrailing)
}

func (p *printer) printTypeListContents(list *syntax.TypeList, slots *scope) {
	gap := gapPreserve
	for i := range list.Types {
		p.emitTriviaSlot(slots, i)
		if i > 0 {
			p.printToken(list.Commas[i-1], gapInline)
			gap = gapSoftline
		}
		p.printType(&list.Types[i], gap)
	}
	p.emitRemainingTrivia(slots, len(list.Types))
}

// firstOptionKeyHasLeadingComment reports whether the first option's name
// starts with a leading comment, which cannot be printed inline.
func (p *printer) firstOptionKeyHasLeadingComment(co *syntax.CompactOptions) bool {
	if len(co.Entries) == 0 {
		return false
	}
	first := co.Entries[0].Path.First()
	return first >= 0 && hasComment(p.tr.leading(first))
}

// printCompactOptions prints `[...]` after a declaration: inline for a
// single entry, one entry per line for several entries or when comments
// force it (LayoutStrict).
func (p *printer) printCompactOptions(co *syntax.CompactOptions) {
	if co == nil || co.Close < 0 {
		return
	}
	slots := p.tr.scope(co.Open)
	n := len(co.Entries)

	forceExpand := len(p.extractOpenTrailing(co.Open)) > 0 || p.firstOptionKeyHasLeadingComment(co)
	// Under trailing rewrite, comments in the middle of an entry and in the
	// final slot render inline; only slots before an entry expand.
	for i := 0; slots != nil && i < len(slots.slots) && i < n; i++ {
		if hasComment(slots.slots[i]) {
			forceExpand = true
			break
		}
	}
	wantBroken := forceExpand || n >= 2

	switch {
	case !wantBroken && n == 1:
		// A single option stays on the declaration's line; its trailing
		// `//` comments become block comments so they don't eat `]`.
		restore := p.ctx.with(lineToBlock(true))
		opt := &co.Entries[0]
		p.printToken(co.Open, gapSpace)
		p.emitTriviaSlot(slots, 0)
		p.printPath(opt.Path, gapNone)
		if opt.Eq >= 0 {
			p.printToken(opt.Eq, gapSpace)
			valueRestore := p.ctx.with(indentExpr(true))
			p.printExpr(opt.Value, gapSpace)
			valueRestore()
		}
		p.emitTriviaSlot(slots, 1)
		// gapInline renders a final slot comment inline after the value,
		// as a reparse would.
		p.emitTrivia(gapInline)
		p.printToken(co.Close, gapInline)
		restore()

	case !wantBroken:
		p.printToken(co.Open, gapSpace)
		p.group(func() {
			p.indent(func() {
				p.softbreak()
				p.emitTriviaSlot(slots, 0)
			})
			p.softbreak()
		})
		p.printToken(co.Close, gapNone)

	default:
		// One entry per line. Leading block comments are not paired with
		// entries (only with array elements).
		defer p.ctx.with(trailingBlockOnNewLine(true), pairLeadingBlock(false))()
		// Only the first trailing comment of `[` stays inline with it; the
		// rest go inside the indentation, where a reparse puts them.
		openTrailing := p.printTokenSplitTrailing(co.Open, gapSpace)
		inlineTrailing, indentedTrailing := splitAfterFirstComment(openTrailing)
		openRestore := p.ctx.with(trailingBlockOnNewLine(false))
		p.emitTrailing(inlineTrailing)
		openRestore()
		closeComments := p.extractCloseComments(co.Close)
		p.indent(func() {
			p.emitTrailing(indentedTrailing)
			for i := range co.Entries {
				// The comma and its trailing comments go first, then the
				// detached slot before the entry, then the entry. A block
				// comment trailing the comma stays on its line.
				if i > 0 {
					restore := p.ctx.with(trailingBlockOnNewLine(false))
					p.printToken(co.Commas[i-1], gapInline)
					restore()
				}
				p.emitTriviaSlot(slots, i)
				opt := &co.Entries[i]
				optGap := gapNewline
				if i > 0 && slots.hasBlankBefore(i) {
					optGap = gapBlankline
				}
				p.printPath(opt.Path, optGap)
				if opt.Eq >= 0 {
					p.printToken(opt.Eq, gapSpace)
					restore := p.ctx.with(indentExpr(true), pathInValueContext(true))
					p.printExpr(opt.Value, gapSpace)
					restore()
				}
			}
			p.emitTriviaSlot(slots, n)
			p.emitCloseTrivia(closeComments, slots.hasBlankBeforeClose())
		})
		p.emitTrivia(gapNone)
		p.emitCloseTok(co.Close, p.f.Text(co.Close), closeComments)
	}
}

// splitAfterFirstComment splits items just after the first comment.
func splitAfterFirstComment(items []item) (head, tail []item) {
	for i, it := range items {
		if !it.isSpace() && !it.unrec {
			return items[:i+1], items[i+1:]
		}
	}
	return items, nil
}
