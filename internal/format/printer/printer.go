// Package printer prints a syntax tree in the Legacy style of the reference
// buf format (protocompile experimental/ast/printer with printer.Legacy()):
// two-space indentation, one declaration per line, non-empty bodies always
// broken and unlimited line width. Comments keep their position relative to
// the code they are attached to (see trivia.go) and are normalized like buf
// does (see comments.go).
//
// The declaration and expression printers (decl.go, expr.go) are a port of
// protocompile experimental/ast/printer (Apache-2.0, Buf Technologies) at the
// reference commit, with the Legacy options fixed. They are kept close to the
// original so upstream changes port line by line; names in comments refer to
// the original functions.
package printer

import (
	"github.com/easyp-tech/easyp/internal/format/syntax"
)

const indentUnit = "  "

// Print appends the formatted file to dst and returns the extended buffer.
// The output is empty for a file without declarations and comments and
// otherwise ends with a newline.
func Print(dst []byte, f *syntax.File) []byte {
	tr := newTrivia(f)
	if len(f.Decls) == 0 && !tr.file.hasComments() {
		return dst
	}
	p := printer{f: f, tr: tr, w: writer{out: dst}}
	start := len(dst)
	decls, srcIdx := canonicalOrder(f)
	p.scope(tr.file, decls, srcIdx, true)

	endGap := gapNone
	if len(f.Decls) > 0 || p.pendingHasComments() {
		endGap = gapNewline
		if tr.file.blankBeforeClose && p.pendingHasComments() {
			endGap = gapBlankline
		}
	}
	p.emitTrivia(endGap)
	if len(p.w.out) == start || p.w.out[len(p.w.out)-1] != '\n' {
		p.w.out = append(p.w.out, '\n')
	}
	return p.w.out
}

type printer struct {
	f       *syntax.File
	tr      *trivia
	w       writer
	pending []item
	ctx     context
	// flat reports that the innermost enclosing group is laid out on one
	// line, so softlines are spaces and softbreaks vanish.
	flat bool
}

// rank orders file-level declarations the way buf's canonical header does;
// declarations of a lower rank precede those of a higher one.
func rank(k syntax.DeclKind) int {
	switch k {
	case syntax.DeclSyntax, syntax.DeclEdition:
		return 0
	case syntax.DeclPackage:
		return 1
	case syntax.DeclImport:
		return 2
	case syntax.DeclOption:
		return 3
	default:
		return 4
	}
}

// scope prints the declarations of the file (fileScope) or of a body,
// leaving the trivia after the last declaration pending (printScopeDecls).
//
// Trivia slots are indexed by source position: srcIdx[i] is the source
// index of decls[i], which differs from i when sorting reordered the file.
// Before each declaration the slots of all source elements up to it are
// flushed, so detached trivia stays at its source position. Like
// protocompile, slots and blank lines are looked up by index, so they follow
// the trivia walker's elements even where those differ from the parsed
// declarations in a broken source.
func (p *printer) scope(s *scope, decls []syntax.Decl, srcIdx []int, fileScope bool) {
	lastSrc := -1
	for i := range decls {
		src := srcIdx[i]
		for k := lastSrc + 1; k <= src; k++ {
			p.emitTriviaSlot(s, k)
		}
		lastSrc = max(lastSrc, src)
		p.decl(&decls[i], p.declGap(decls, s, i, src, fileScope))
	}
	p.emitRemainingTrivia(s, lastSrc+1)
}

// declGap mirrors protocompile's declGap: in the file header a blank line
// separates the syntax declaration from anything but package and precedes
// the first import and the first option, imports and options are never
// separated, and elsewhere a blank line is kept iff the source had one.
func (p *printer) declGap(decls []syntax.Decl, s *scope, i, src int, fileScope bool) gapStyle {
	if i == 0 {
		if fileScope {
			return gapNone
		}
		return gapNewline
	}
	curr := &decls[i]
	if fileScope {
		prevRank, currRank := rank(decls[i-1].Kind), rank(curr.Kind)
		switch {
		case prevRank != currRank && (curr.Kind == syntax.DeclImport || curr.Kind == syntax.DeclOption):
			return gapBlankline
		case prevRank == 0 && curr.Kind != syntax.DeclPackage:
			return gapBlankline
		case curr.Kind == syntax.DeclImport || curr.Kind == syntax.DeclOption:
			return gapNewline
		}
	}
	if s.hasBlankBefore(src) {
		return gapBlankline
	}
	return gapNewline
}

// printToken prints code token i after its leading trivia, then its
// trailing comments. A negative i is a missing token and prints nothing.
func (p *printer) printToken(i int, gap gapStyle) {
	if i < 0 {
		return
	}
	p.printTokenAs(i, gap, p.f.Text(i))
}

// printTokenAs prints token i with replacement text, keeping its trivia.
//
// Like protocompile, a token the trivia walker never reached only gets its
// gap, leaving pending comments for the next token, and a zero-length token
// (the close of an unclosed bracket) leaves its leading comments pending.
func (p *printer) printTokenAs(i int, gap gapStyle, text []byte) {
	indexed := p.tr.tokens[i].indexed
	if indexed {
		p.appendPending(p.tr.leading(i))
	}
	if len(text) > 0 {
		if indexed {
			p.emitTrivia(gap)
		} else {
			p.emitGap(gap)
		}
		p.w.text(text)
	}
	if indexed {
		p.emitTrailing(p.tr.trailing(i))
	}
}

// printTokenSplitTrailing prints token i without its trailing comments and
// returns them for the caller to emit at a safer boundary.
func (p *printer) printTokenSplitTrailing(i int, gap gapStyle) []item {
	trailing := p.extractOpenTrailing(i)
	if len(trailing) == 0 {
		p.printToken(i, gap)
		return nil
	}
	p.appendPending(p.tr.leading(i))
	p.emitTrivia(gap)
	p.w.text(p.f.Text(i))
	return trailing
}

// extractOpenTrailing returns the trailing trivia of token i if it holds
// comments.
func (p *printer) extractOpenTrailing(i int) []item {
	if trailing := p.tr.trailing(i); hasComment(trailing) {
		return trailing
	}
	return nil
}

// extractCloseComments returns the leading trivia of a close bracket if it
// holds comments.
func (p *printer) extractCloseComments(closeTok int) []item {
	if leading := p.tr.leading(closeTok); hasComment(leading) {
		return leading
	}
	return nil
}

// emitCloseTok prints a close bracket whose leading comments, if any, were
// already emitted inside the scope.
func (p *printer) emitCloseTok(closeTok int, text []byte, closeComments []item) {
	if len(closeComments) > 0 {
		p.emitGap(gapNewline)
		p.w.text(text)
		p.emitTrailing(p.tr.trailing(closeTok))
		return
	}
	p.printTokenAs(closeTok, gapNewline, text)
}

// emitTriviaSlot appends the detached trivia of slot i of s.
func (p *printer) emitTriviaSlot(s *scope, i int) {
	if s != nil && i < len(s.slots) {
		p.appendPending(s.slots[i])
	}
}

// emitRemainingTrivia appends the detached trivia of slots i and later.
func (p *printer) emitRemainingTrivia(s *scope, i int) {
	for ; s != nil && i < len(s.slots); i++ {
		p.emitTriviaSlot(s, i)
	}
}

// emitCommaTrivia emits the comments of a separator that is not printed:
// its trailing comments with the modifiers mods applied.
//
// buf drops the separator's leading comments (deviation 7). EasyP keeps
// them, followed by the separator's trailing comments, as comments before
// the next element, each on its own line: a second run attaches them there
// and prints them the same way.
func (p *printer) emitCommaTrivia(sep int, mods ...modifier) {
	if sep < 0 {
		return
	}
	if leading := p.tr.leading(sep); p.tr.tokens[sep].indexed && hasComment(leading) {
		p.appendPending(leading)
		p.appendPending(p.tr.trailing(sep))
		return
	}
	defer p.ctx.with(mods...)()
	p.emitTrailing(p.tr.trailing(sep))
}

// flushSlotComments flushes pending slot comments, each on its own line,
// keeping a blank line before the first one.
func (p *printer) flushSlotComments() {
	newlines := 0
	for _, it := range p.pending {
		if it.unrec {
			continue
		}
		if !it.isSpace() {
			break
		}
		if it.isNewline() {
			newlines++
		}
	}
	p.emitTrivia(commentGap(gapNewline, false, newlines))
}

// emitCloseTrivia emits a close bracket's leading comments or the pending
// slot comments inside the scope's indentation.
func (p *printer) emitCloseTrivia(closeComments []item, blankBeforeClose bool) {
	switch {
	case len(closeComments) > 0:
		p.emitCloseComments(closeComments, blankBeforeClose)
	case p.pendingHasComments():
		p.flushSlotComments()
	}
}

// indent prints fn one indentation level deeper.
func (p *printer) indent(fn func()) {
	p.w.level++
	fn()
	p.w.level--
}

// group prints fn on one line unless that requires a line break, and then
// prints it again broken, like a dom.Group that never breaks on width.
func (p *printer) group(fn func()) {
	savedW := p.w
	savedPending := append([]item(nil), p.pending...)
	savedCtx := p.ctx
	savedFlat := p.flat

	p.flat = true
	breaks := p.w.breaks
	fn()
	if p.w.breaks != breaks {
		p.w = savedW
		p.pending = append(p.pending[:0], savedPending...)
		p.ctx = savedCtx
		p.flat = false
		fn()
	}
	p.flat = savedFlat
}

// softbreak is a line break in a broken group and nothing in a flat one.
func (p *printer) softbreak() {
	if !p.flat {
		p.w.newline(1)
	}
}

func (p *printer) decl(d *syntax.Decl, gap gapStyle) {
	if d.Kind == syntax.DeclEmpty {
		// The `;` is dropped but its comments are kept. A `;` the trivia
		// walker never reached prints nothing, not even its gap.
		if !p.tr.tokens[d.Start].indexed {
			return
		}
		p.appendPending(p.tr.leading(d.Start))
		p.emitTrivia(gap)
		p.emitTrailing(p.tr.trailing(d.Start))
		return
	}
	if d.Kind == syntax.DeclBody {
		// Like protocompile, a bare body ignores the gap: its `{` follows
		// the previous declaration after a space.
		p.body(d.Body)
		return
	}
	h := p.f.Header(d)
	switch d.Kind {
	case syntax.DeclSyntax, syntax.DeclEdition:
		p.printSyntax(h, gap)
	case syntax.DeclPackage:
		p.printPackage(h, gap)
	case syntax.DeclImport:
		p.printImport(h, gap)
	case syntax.DeclRange:
		p.printRange(h, gap)
	default:
		p.printDef(h, d.Body, gap)
	}
}

// body prints `{ ... }`: `{}` when it holds neither declarations nor
// comments, otherwise one declaration per line (printBody).
func (p *printer) body(b *syntax.Body) {
	defer p.ctx.with(lineToBlock(false))()
	s := p.tr.scope(b.Open)
	p.printToken(b.Open, gapSpace)

	closeComments := p.extractCloseComments(b.Close)
	printable := false
	for _, d := range b.Decls {
		if d.Kind != syntax.DeclEmpty {
			printable = true
			break
		}
	}
	if !printable && !s.hasComments() && !p.scopeHasAttachedComments(b.Open) && len(closeComments) == 0 {
		p.printToken(b.Close, gapNone)
		return
	}

	p.indent(func() {
		srcIdx := make([]int, len(b.Decls))
		for i := range srcIdx {
			srcIdx[i] = i
		}
		p.scope(s, b.Decls, srcIdx, false)
		if len(closeComments) > 0 || p.pendingHasComments() {
			p.emitCloseComments(closeComments, s.hasBlankBeforeClose())
		}
	})
	p.emitCloseTok(b.Close, p.f.Text(b.Close), closeComments)
}

// scopeHasAttachedComments reports whether the open bracket at token open,
// its close bracket or any token directly inside has attached comments.
func (p *printer) scopeHasAttachedComments(open int) bool {
	t := p.tr
	openItem := int(t.itemOf[open])
	closeItem := int(t.match[openItem])
	if closeItem < 0 {
		// An unfused bracket is its own close token, like protocompile's
		// StartEnd of a leaf token, and has no interior.
		return hasComment(t.tokens[open].trailing) || hasComment(t.tokens[open].leading)
	}
	if hasComment(t.tokens[open].trailing) || hasComment(t.tokens[t.items[closeItem].tok].leading) {
		return true
	}
	w := walker{t: t, pos: openItem + 1, start: openItem + 1, end: closeItem}
	for i := w.next(); i >= 0; i = w.next() {
		if w.skippable(i) {
			continue
		}
		a := t.tokens[t.items[i].tok]
		if hasComment(a.leading) || hasComment(a.trailing) {
			return true
		}
	}
	return false
}

// emitCloseComments emits the pending scope comments and the leading
// comments of a close bracket inside the scope's indentation.
func (p *printer) emitCloseComments(comments []item, blankBeforeClose bool) {
	for _, it := range p.pending {
		if it.isSpace() || it.unrec {
			continue
		}
		p.w.newline(1)
		p.emitComment(it.text)
	}
	p.pending = p.pending[:0]

	gap := gapNewline
	if blankBeforeClose {
		gap = gapBlankline
	}
	newlineRun := 0
	for _, it := range comments {
		if it.isSpace() {
			if it.isNewline() {
				newlineRun++
			}
			continue
		}
		if it.unrec {
			continue
		}
		if newlineRun >= 2 {
			gap = gapBlankline
		}
		newlineRun = 0
		p.emitGap(gap)
		p.emitComment(it.text)
		gap = gapNewline
	}
}
