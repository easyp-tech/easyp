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

package syntax

// Port of protocompile experimental/parser (Apache-2.0, Buf Technologies) at
// the reference commit: parse.go, parse_decl.go, parse_def.go,
// parse_delimited.go, parse_expr.go, parse_path.go, parse_type.go and
// parse_state.go. Function names follow the original so upstream changes
// port line by line. Diagnostics keep only what buf prints for a rejected
// file: the position of the reported span's start; messages are EasyP's own.

import (
	"unicode"
	"unicode/utf8"

	"github.com/easyp-tech/easyprotoc/lexer"
)

type parser struct {
	f    *File
	errs []Error
	// exprDepth limits expression nesting like protocompile.
	exprDepth int
	// syntax is the file's syntax mode, known during legalization.
	syntax syntaxMode
	// importOption reports an `import option` seen during legalization.
	importOption bool
}

// maxExpressionNestingDepth is protocompile's internal limit.
const maxExpressionNestingDepth = 64

// errorAt records an error at the start of token i; -1 records nothing,
// like a diagnostic without a span.
func (p *parser) errorAt(i int, msg string) {
	if i < 0 {
		return
	}
	p.errs = append(p.errs, Error{offset: p.f.ts.Starts[i], Message: msg})
}

func (p *parser) errorAtOffset(offset uint32, msg string) {
	p.errs = append(p.errs, Error{offset: offset, Message: msg})
}

// cursor walks the tokens [pos, end) like protocompile's token.Cursor: it
// skips comments and unrecognized bytes, and steps over a fused bracket
// group or a run of adjacent strings as one token.
type cursor struct {
	f        *File
	pos, end int
}

func (c *cursor) peek() int {
	for i := c.pos; i < c.end; i++ {
		if !c.f.IsSkippable(i) {
			return i
		}
	}
	return -1
}

func (c *cursor) next() int {
	i := c.peek()
	if i < 0 {
		c.pos = c.end
		return -1
	}
	c.pos = c.f.jump(i) + 1
	return i
}

func (c *cursor) done() bool { return c.peek() < 0 }

func (c *cursor) clone() *cursor {
	clone := *c
	return &clone
}

// rest returns the remaining tokens.
func (c *cursor) rest() []int {
	clone := c.clone()
	var toks []int
	for i := clone.next(); i >= 0; i = clone.next() {
		toks = append(toks, i)
	}
	return toks
}

// seekToEnd moves to the end and returns the offset of protocompile's
// "just after" span: the end of the file for the file cursor, the closing
// bracket for the contents of a bracket group.
func (c *cursor) seekToEnd() uint32 {
	c.pos = c.end
	f := c.f
	if c.end >= f.Len() {
		return f.eof()
	}
	return f.ts.Starts[c.end]
}

// eof is the offset just after the last non-whitespace character.
func (f *File) eof() uint32 {
	for i := len(f.src); i > 0; {
		r, size := utf8.DecodeLastRune(f.src[:i])
		if !unicode.Is(unicode.Pattern_White_Space, r) {
			return uint32(i-size) + 1
		}
		i -= size
	}
	return 1
}

// jump returns the last token of the group starting at i: the partner of a
// fused bracket or the last of adjacent strings, i itself otherwise.
func (f *File) jump(i int) int {
	if m := int(f.match[i]); m > i && !f.Is(i, "<") {
		return m
	}
	return i
}

// children returns a cursor over the contents of the fused group at open.
func (c *cursor) children(open int) *cursor {
	return &cursor{f: c.f, pos: open + 1, end: int(c.f.match[open])}
}

// Token predicates, following protocompile's keyword view of tokens: a
// fused bracket is a different keyword than an unfused one.

func (f *File) isIdent(i int) bool { return i >= 0 && f.Kind(i) == lexer.KindIdent }

func (f *File) isNumber(i int) bool {
	return i >= 0 && (f.Kind(i) == lexer.KindInt || f.Kind(i) == lexer.KindFloat)
}

func (f *File) isString(i int) bool { return i >= 0 && f.Kind(i) == lexer.KindString }

func (f *File) isFused(i int, open string) bool {
	return f.Is(i, open) && int(f.match[i]) > i
}

func (f *File) isParens(i int) bool   { return f.isFused(i, "(") }
func (f *File) isBrackets(i int) bool { return f.isFused(i, "[") }
func (f *File) isBraces(i int) bool   { return f.isFused(i, "{") }

func (f *File) canStartPath(i int) bool {
	return f.isIdent(i) || f.Is(i, ".") || f.Is(i, "/") || f.isParens(i)
}

func (f *File) canStartDecl(i int) bool {
	return f.canStartPath(i) || f.Is(i, ";") || f.isBraces(i)
}

func (f *File) canStartExpr(i int) bool {
	return f.canStartPath(i) || f.isNumber(i) || f.isString(i) ||
		f.Is(i, "-") || f.isBraces(i) || f.isBrackets(i) || f.Is(i, "<")
}

func (f *File) canStartOptions(i int) bool { return f.isBrackets(i) }
func (f *File) canStartBody(i int) bool    { return f.isBraces(i) }

func (f *File) isModifier(i int) bool {
	switch string(f.Text(i)) {
	case "stream", "export", "local", "weak", "public", "option":
		return f.isIdent(i)
	}
	return false
}

func (f *File) isFieldTypeModifier(i int) bool {
	switch string(f.Text(i)) {
	case "optional", "repeated", "required":
		return f.isIdent(i)
	}
	return false
}

func (f *File) isTypeModifier(i int) bool {
	return f.isIdent(i) && (f.Is(i, "export") || f.Is(i, "local"))
}

func (f *File) isImportModifier(i int) bool {
	return f.isIdent(i) && (f.Is(i, "weak") || f.Is(i, "public") || f.Is(i, "option"))
}

func (f *File) isMethodTypeModifier(i int) bool { return f.Is(i, "stream") && f.isIdent(i) }

// parseFile implements protocompile's parse loop.
func (p *parser) parseFile() {
	c := &cursor{f: p.f, pos: 0, end: p.f.Len()}
	for !c.done() {
		mark := c.pos
		if d, ok := p.parseDecl(c, nounTopLevel); ok {
			p.f.Decls = append(p.f.Decls, d)
		}
		if c.pos == mark {
			// protocompile panics here; never loop forever.
			c.next()
		}
	}
}

func (p *parser) parseDecl(c *cursor, in noun) (Decl, bool) {
	f := p.f
	first := c.peek()
	if first < 0 {
		return Decl{}, false
	}
	var unexpected []int
	for !c.done() && !f.canStartDecl(first) {
		unexpected = append(unexpected, c.next())
		first = c.peek()
	}
	switch len(unexpected) {
	case 0:
	case 1:
		p.errorAt(unexpected[0], "unexpected token")
	case 2:
		p.errorAt(unexpected[0], "unexpected tokens")
	}
	if first < 0 {
		return Decl{}, false
	}

	if f.Is(first, ";") {
		c.next()
		return Decl{Kind: DeclEmpty, Start: first, End: first + 1}, true
	}
	if f.canStartBody(first) {
		c.next()
		return p.parseBody(first, in, Decl{Kind: DeclBody, Start: first}), true
	}
	if !f.canStartPath(first) {
		return Decl{}, false
	}

	mark := c.pos
	ty, path := p.parseTypeAndPath(c, false, false)

	kw := -1
	if base := ty.removePrefixes(); base != nil && base.Kind == TypePath {
		kw = f.pathAsIdent(base.Path)
	}

	next := c.peek()
	switch {
	case (f.Is(kw, "syntax") || f.Is(kw, "edition")) && in == nounTopLevel:
		h := &Header{Keyword: kw, Returns: -1, Eq: -1, Semi: -1}
		kind := DeclSyntax
		if f.Is(kw, "edition") {
			kind = DeclEdition
		}
		if c.done() {
			p.errorAtOffset(c.clone().seekToEnd(), "unexpected end of file")
		} else {
			eq, ok := p.parsePunct(c, "=")
			h.Eq = eq
			if !ok {
				p.punctError(c, eq)
			}
			if h.Eq >= 0 || f.canStartExpr(c.peek()) {
				h.Value = p.parseExpr(c, inNone)
			}
			h.Options = p.tryParseOptions(c)
			semi, ok := p.parsePunct(c, ";")
			h.Semi = semi
			if !ok && h.Value != nil {
				p.punctError(c, semi)
			}
		}
		return p.finishDecl(kind, h, kw), true

	case f.Is(kw, "package") && in == nounTopLevel:
		h := &Header{Keyword: kw, Name: path, Returns: -1, Eq: -1, Semi: -1}
		if c.done() && path.IsZero() {
			p.errorAtOffset(c.clone().seekToEnd(), "unexpected end of file")
		} else {
			h.Options = p.tryParseOptions(c)
			semi, ok := p.parsePunct(c, ";")
			h.Semi = semi
			if !ok {
				p.punctError(c, semi)
			}
		}
		return p.finishDecl(DeclPackage, h, kw), true

	case f.Is(kw, "import") &&
		(in == nounTopLevel || f.pathAsIdent(path) < 0 || f.isString(next)) &&
		!f.Is(next, "="):
		h := &Header{Keyword: kw, Returns: -1, Eq: -1, Semi: -1}
		for id := f.pathAsIdent(path); id >= 0 && f.isModifier(id); id = f.pathAsIdent(path) {
			h.Modifiers = append(h.Modifiers, id)
			path = Path{}
			if f.canStartPath(c.peek()) {
				path = p.parsePath(c)
			}
		}
		if !path.IsZero() {
			h.Value = &Expr{Kind: ExprPath, Path: path}
		}
		if h.Value == nil && f.canStartExpr(next) {
			h.Value = p.parseExpr(c, inNone)
		}
		h.Options = p.tryParseOptions(c)
		if h.Value == nil && c.done() {
			p.errorAtOffset(c.clone().seekToEnd(), "unexpected end of file")
		} else {
			semi, ok := p.parsePunct(c, ";")
			h.Semi = semi
			if !ok {
				p.punctError(c, semi)
			}
		}
		return p.finishDecl(DeclImport, h, kw), true

	case (f.Is(kw, "reserved") || f.Is(kw, "extensions")) && !f.Is(next, "="):
		c.pos = mark
		return p.parseRange(c), true
	}

	d := &defParser{p: p, c: c, kw: kw, in: in, h: &Header{
		Type: ty, Name: path, Keyword: -1, Returns: -1, Eq: -1, Semi: -1,
	}, inputs: -1, outputs: -1, braces: -1}
	return d.parse(), true
}

// finishDecl sets the token range of a declaration without a body.
func (p *parser) finishDecl(kind DeclKind, h *Header, start int) Decl {
	return Decl{Kind: kind, Start: start, End: p.f.headerEnd(h, start) + 1, Header: h}
}

func (p *parser) parseBody(braces int, in noun, d Decl) Decl {
	c := (&cursor{f: p.f}).children(braces)
	body := &Body{Open: braces, Close: int(p.f.match[braces])}
	for !c.done() {
		mark := c.pos
		if next, ok := p.parseDecl(c, in); ok {
			body.Decls = append(body.Decls, next)
		}
		if c.pos == mark {
			c.next()
		}
	}
	d.Body = body
	d.End = body.Close + 1
	return d
}

func (p *parser) parseRange(c *cursor) Decl {
	f := p.f
	kw := c.next()
	h := &Header{Keyword: kw, Returns: -1, Eq: -1, Semi: -1}
	badExpr := false
	if !f.canStartOptions(c.peek()) {
		last := -1
		d := delimitedSpec{
			delims:   []string{","},
			required: true,
			start:    f.canStartExpr,
			stop: func(t int) bool {
				if f.Is(t, ";") || f.isBrackets(t) {
					return true
				}
				if last >= 0 && f.isIdent(t) {
					return f.lineOfEnd(last) != f.Line(t)
				}
				return false
			},
		}
		delimited(p, c, d, func(c *cursor) (*Expr, bool) {
			last = c.peek()
			e := p.parseExpr(c, inNone)
			badExpr = e == nil
			return e, e != nil
		}, func(e *Expr, comma int) bool {
			h.Ranges = append(h.Ranges, *e)
			h.RangeCommas = append(h.RangeCommas, comma)
			return true
		})
		// RangeCommas[i] separates Ranges[i] and Ranges[i+1].
		if n := len(h.RangeCommas); n > 0 {
			h.RangeCommas = h.RangeCommas[:n-1]
		}
	}
	h.Options = p.tryParseOptions(c)
	semi, ok := p.parsePunct(c, ";")
	h.Semi = semi
	if !ok && (h.Options != nil || !badExpr) {
		p.punctError(c, semi)
	}
	return p.finishDecl(DeclRange, h, kw)
}

// lineOfEnd returns the 0-based line of the end of token i (protocompile's
// Span().EndLoc() of a possibly fused token).
func (f *File) lineOfEnd(i int) int {
	last := f.jump(i)
	end := f.ts.Starts[last] + f.ts.Lens[last]
	if end > 0 && f.ts.Lens[last] > 0 {
		end--
	}
	return lineOf(f.lines, end)
}

func (p *parser) parseTypeList(parens int, list *TypeList, in typePlace) {
	f := p.f
	list.Open, list.Close = parens, int(f.match[parens])
	d := delimitedSpec{delims: []string{","}, required: true, exhaust: true, start: f.canStartPath}
	delimited(p, p.childCursor(parens), d, func(c *cursor) (*Type, bool) {
		ty := p.parseType(c, in)
		return ty, ty != nil
	}, func(ty *Type, comma int) bool {
		list.Types = append(list.Types, *ty)
		list.Commas = append(list.Commas, comma)
		return true
	})
	if n := len(list.Commas); n > 0 {
		list.Commas = list.Commas[:n-1]
	}
}

func (p *parser) childCursor(open int) *cursor {
	return (&cursor{f: p.f}).children(open)
}

func (p *parser) tryParseOptions(c *cursor) *CompactOptions {
	if !p.f.canStartOptions(c.peek()) {
		return nil
	}
	return p.parseOptions(c.next())
}

func (p *parser) parseOptions(brackets int) *CompactOptions {
	f := p.f
	o := &CompactOptions{Open: brackets, Close: int(f.match[brackets])}
	d := delimitedSpec{delims: []string{","}, required: true, exhaust: true, start: f.canStartPath}
	delimited(p, p.childCursor(brackets), d, func(c *cursor) (*OptionEntry, bool) {
		path := p.parsePath(c)
		if path.IsZero() {
			return nil, false
		}
		eq := c.peek()
		switch {
		case f.Is(eq, ":"):
			p.errorAt(eq, "unexpected `:` in compact option")
			c.next()
		case f.Is(eq, "="):
			c.next()
		default:
			p.errorAt(eq, "unexpected token in compact options")
			eq = -1
		}
		e := &OptionEntry{Path: path, Eq: eq, Value: p.parseExpr(c, inNone)}
		return e, e.Value != nil
	}, func(e *OptionEntry, comma int) bool {
		o.Entries = append(o.Entries, *e)
		o.Commas = append(o.Commas, comma)
		return true
	})
	if n := len(o.Commas); n > 0 {
		o.Commas = o.Commas[:n-1]
	}
	return o
}

// parsePunct consumes want if it is next. Otherwise it returns -1 and the
// offending token through punctError.
func (p *parser) parsePunct(c *cursor, want string) (int, bool) {
	next := c.peek()
	if p.f.Is(next, want) {
		return c.next(), true
	}
	return -1, false
}

// punctError reports a missing punctuation token at the next token, or at
// the end of the cursor when there is none.
func (p *parser) punctError(c *cursor, _ int) {
	next := c.peek()
	if next < 0 {
		p.errorAtOffset(c.seekToEnd(), "unexpected end of input")
		return
	}
	p.errorAt(next, "unexpected token")
}

// delimitedSpec is protocompile's delimited[T] without the type parameter.
type delimitedSpec struct {
	delims                      []string
	required, exhaust, trailing bool
	start, stop                 func(int) bool
}

func (d *delimitedSpec) isDelim(f *File, i int) bool {
	for _, s := range d.delims {
		if f.Is(i, s) {
			return true
		}
	}
	return false
}

// delimited ports protocompile's delimited.iter: values separated by
// delimiters, with recovery from missing, extra and leading delimiters and
// from junk between values. yield receives each value and the delimiter
// after it (-1 for none).
func delimited[T any](p *parser, c *cursor, d delimitedSpec, parse func(*cursor) (T, bool), yield func(T, int) bool) {
	f := p.f
	if len(d.delims) == 0 {
		d.delims = []string{","}
	}
	delim := -1
	if next := c.peek(); d.isDelim(f, next) {
		c.next()
		p.errorAt(next, "unexpected leading delimiter")
	}
	needDelim := false
	for !c.done() {
		badPrefix := false
		if !d.start(c.peek()) {
			if d.stop != nil && d.stop(c.peek()) {
				break
			}
			first := c.next()
			for !c.done() && !d.start(c.peek()) {
				if d.stop != nil && d.stop(c.peek()) {
					break
				}
				c.next()
			}
			badPrefix = true
			p.errorAt(first, "unexpected tokens")
		}
		valueStart := c.peek()
		v, ok := parse(c)
		if !ok {
			break
		}
		if !badPrefix && needDelim && delim < 0 {
			p.errorAt(valueStart, "missing delimiter")
		}
		needDelim = d.required
		delim = -1
		for d.isDelim(f, c.peek()) {
			next := c.next()
			if delim < 0 {
				delim = next
				continue
			}
			p.errorAt(next, "extra delimiter")
		}
		if !yield(v, delim) {
			break
		}
		if delim < 0 && d.required && !d.exhaust {
			if d.stop == nil || d.stop(c.peek()) {
				break
			}
		}
	}
	switch {
	case d.exhaust && !c.done():
		p.errorAt(c.peek(), "unexpected tokens")
	case !d.trailing && delim >= 0:
		p.errorAt(delim, "unexpected trailing delimiter")
	}
}

// defParser ports protocompile's defParser.
type defParser struct {
	p  *parser
	c  *cursor
	kw int
	in noun
	h  *Header
	// inputs, outputs and braces are the first fused token of each kind.
	inputs, outputs, braces int
	// outputTy is a return type written without parentheses.
	outputTy *Type
}

// The parts a definition may continue with, in the order they must appear;
// zero is none.
const (
	_ = iota
	followInputs
	followOutputs
	followValue
	followOptions
	followBody
)

func (d *defParser) canStart(k int) bool {
	f := d.p.f
	next := d.c.peek()
	switch k {
	case followInputs:
		return f.isParens(next)
	case followOutputs:
		return f.Is(next, "returns") && f.isIdent(next)
	case followValue:
		switch {
		case f.Is(next, "="):
			return true
		case f.canStartPath(next):
			return false
		case f.isBrackets(next), f.isBraces(next):
			return false
		case f.canStartExpr(next):
			return d.h.Value == nil && d.h.Options == nil && d.braces < 0
		}
		return false
	case followOptions:
		return f.canStartOptions(next)
	case followBody:
		return f.canStartBody(next)
	}
	return false
}

// follow parses one follower and returns its first token, -1 when nothing
// was parsed.
func (d *defParser) follow(k int) int {
	p, c, f := d.p, d.c, d.p.f
	switch k {
	case followInputs:
		next := c.next()
		if d.inputs < 0 {
			d.inputs = next
		}
		return next
	case followOutputs:
		returns := c.next()
		if d.h.Returns < 0 {
			d.h.Returns = returns
		}
		var ty *Type
		list := -1
		if f.isParens(c.peek()) {
			list = c.next()
		}
		if list < 0 && f.canStartPath(c.peek()) {
			ty = p.parseType(c, typeAfterReturns)
		} else if list < 0 {
			p.punctError(c, -1)
			return -1
		}
		if d.outputs < 0 && d.outputTy == nil {
			if list >= 0 {
				d.outputs = list
			} else {
				d.outputTy = ty
			}
		}
		return returns
	case followValue:
		eq, ok := p.parsePunct(c, "=")
		if !ok {
			p.punctError(c, -1)
		}
		start := c.peek()
		expr := p.parseExpr(c, inNone)
		if expr == nil {
			return -1
		}
		if d.h.Value == nil {
			d.h.Eq = eq
			d.h.Value = expr
		}
		if eq >= 0 {
			return eq
		}
		return start
	case followOptions:
		next := c.next()
		if d.h.Options == nil {
			d.h.Options = p.parseOptions(next)
		}
		return next
	case followBody:
		next := c.next()
		if d.braces < 0 {
			d.braces = next
		}
		return next
	}
	return -1
}

func (d *defParser) parse() Decl {
	p, c, f := d.p, d.c, d.p.f
	skipSemi := false
	last := 0
	for !c.done() {
		mark := c.pos
		idx := 0
		for k := followInputs; k <= followBody; k++ {
			if d.canStart(k) {
				idx = k
				break
			}
		}
		if idx == 0 {
			break
		}
		next := d.follow(idx)
		if c.pos == mark {
			c.next()
		}
		if next < 0 {
			continue
		}
		switch {
		case idx < last:
			p.errorAt(next, "unexpected token after definition")
		case idx == last:
			p.errorAt(next, "more than one")
		default:
			last = idx
		}
		if last == followBody {
			skipSemi = true
			break
		}
	}
	if !skipSemi {
		semi, ok := p.parsePunct(c, ";")
		d.h.Semi = semi
		if !ok {
			p.punctError(c, -1)
		}
	}

	h := d.h
	if d.in == nounEnum {
		if h.Type != nil && h.Type.Kind == TypePath && h.Name.IsZero() && d.braces < 0 {
			h.Name = h.Type.Path
			h.Type = nil
		}
	}
	if d.inputs >= 0 {
		h.Inputs = &TypeList{}
		p.parseTypeList(d.inputs, h.Inputs, typeMethodIns)
	}
	if d.outputs >= 0 {
		h.Outputs = &TypeList{}
		p.parseTypeList(d.outputs, h.Outputs, typeMethodOuts)
	} else if d.outputTy != nil {
		p.errorAt(d.outputTy.first(f), "missing `(...)` around method return type")
		h.Outputs = &TypeList{Open: -1, Close: -1, Types: []Type{*d.outputTy}}
	}

	start := h.first(f)
	decl := Decl{Kind: DeclDef, Start: start, Header: h}
	h.hasBody = d.braces >= 0
	if d.braces >= 0 {
		in := nounDef
		kw := ""
		if d.kw >= 0 {
			kw = string(f.Text(d.kw))
		}
		switch kw {
		case "message":
			in = nounMessage
		case "enum":
			in = nounEnum
		case "service":
			in = nounService
		case "extend":
			in = nounExtend
		case "group":
			in = nounField
		case "oneof":
			in = nounOneof
		case "rpc":
			in = nounMethod
		}
		decl = p.parseBody(d.braces, in, decl)
		if start < 0 {
			decl.Start = d.braces
		}
		if h.Semi > decl.End-1 {
			decl.End = h.Semi + 1
		}
	} else {
		decl.End = f.headerEnd(h, start) + 1
	}
	if decl.Start < 0 {
		decl.Start = decl.End - 1
	}
	h.classify(f)
	if h.Def == DefOption {
		decl.Kind = DeclOption
	}
	return decl
}

// typePlace says where a type is parsed, which changes how modifiers bind.
type typePlace uint8

const (
	_ typePlace = iota
	typeDecl
	typeParams
	typeMethodIns
	typeMethodOuts
	typeAfterReturns
)

func (p *parser) parseType(c *cursor, where typePlace) *Type {
	ty, _ := p.parseTypeImpl(c, where, false)
	return ty
}

func (p *parser) parseTypeAndPath(c *cursor, _, _ bool) (*Type, Path) {
	return p.parseTypeImpl(c, typeDecl, true)
}

func (p *parser) parseTypeImpl(c *cursor, where typePlace, pathAfter bool) (*Type, Path) {
	f := p.f
	isList, isInMethod := false, false
	switch where {
	case typeMethodIns, typeMethodOuts, typeAfterReturns:
		isInMethod = true
		isList = true
	case typeParams:
		isList = true
	}

	var mods []int
	var tyPath Path
	for !c.done() && tyPath.IsZero() {
		next := c.peek()
		if !f.canStartPath(next) {
			break
		}
		tyPath = p.parsePath(c)
		if tyPath.Absolute() {
			break
		}
		ident := tyPath.Components[0].Name
		if !f.isIdent(ident) || tyPath.Components[0].Ext != nil {
			break
		}
		if !isList && len(mods) == 0 &&
			(f.Is(ident, "package") || f.Is(ident, "extend") || f.Is(ident, "option")) &&
			!f.canStartPath(c.peek()) {
			kw, path := f.splitPath(tyPath, 1)
			if !path.IsZero() {
				return &Type{Kind: TypePath, Path: kw}, path
			}
		}
		_, rest := f.splitPath(tyPath, 1)
		isMod := false
		switch {
		case f.isFieldTypeModifier(ident):
			isMod = !isList || rest.IsZero()
		case f.isTypeModifier(ident), f.isImportModifier(ident):
			isMod = rest.IsZero()
		case f.isMethodTypeModifier(ident):
			isMod = isInMethod || rest.IsZero()
		}
		if isMod {
			mods = append(mods, ident)
			tyPath = rest
		}
	}

	if tyPath.IsZero() {
		if len(mods) == 0 {
			return nil, Path{}
		}
		last := mods[len(mods)-1]
		tyPath = f.makePath(last, last)
		mods = mods[:len(mods)-1]
	}

	ty := &Type{Kind: TypePath, Path: tyPath}
	if angles := c.peek(); f.Is(angles, "<") {
		c.next()
		ty = &Type{Kind: TypeGeneric, Path: tyPath, Args: &TypeList{Open: angles, Close: -1}}
		d := delimitedSpec{
			delims: []string{","}, required: true, start: f.canStartPath,
			stop: func(t int) bool { return f.Is(t, ">") || f.Is(t, "=") },
		}
		delimited(p, c, d, func(c *cursor) (*Type, bool) {
			arg := p.parseType(c, typeParams)
			return arg, arg != nil
		}, func(arg *Type, comma int) bool {
			ty.Args.Types = append(ty.Args.Types, *arg)
			ty.Args.Commas = append(ty.Args.Commas, comma)
			return true
		})
		if n := len(ty.Args.Commas); n > 0 {
			ty.Args.Commas = ty.Args.Commas[:n-1]
		}
		if f.Is(c.peek(), ">") {
			closeTok := c.next()
			ty.Args.Close = closeTok
			f.fuse(angles, closeTok)
		}
	}

	var path Path
	if pathAfter {
		next := c.peek()
		if f.canStartPath(next) {
			path = p.parsePath(c)
		} else if !isList && ty.Kind == TypePath && len(mods) > 0 {
			path = tyPath
			last := mods[len(mods)-1]
			tyPath = f.makePath(last, last)
			mods = mods[:len(mods)-1]
			ty = &Type{Kind: TypePath, Path: tyPath}
		}
	}

	for i := len(mods) - 1; i >= 0; i-- {
		ty = &Type{Kind: TypePrefixed, Prefix: mods[i], Inner: ty}
	}
	return ty, path
}

func (f *File) fuse(a, b int) {
	f.match[a], f.match[b] = int32(b), int32(a)
}

func (p *parser) parsePath(c *cursor) Path {
	f := p.f
	start := c.peek()
	if !f.canStartPath(start) {
		p.errorAt(start, "unexpected token, expected a path")
		return Path{}
	}
	prevSep := -1
	if f.Is(start, ".") || f.Is(start, "/") {
		prevSep = c.next()
	}
	done := false
	end := start
	for !done && !c.done() {
		next := c.peek()
		first := start == next
		switch {
		case f.Is(next, ".") || f.Is(next, "/"):
			if prevSep >= 0 {
				for {
					prevSep = c.next()
					n := c.peek()
					if !f.Is(n, ".") && !f.Is(n, "/") {
						break
					}
				}
				p.errorAt(next, "unexpected tokens in path")
			} else {
				prevSep = c.next()
			}
		case f.isIdent(next):
			if !first && prevSep < 0 {
				done = true
				continue
			}
			end = next
			prevSep = -1
			c.next()
		case f.isParens(next):
			if !first && prevSep < 0 {
				done = true
				continue
			}
			contents := p.childCursor(next)
			p.parsePath(contents)
			if !contents.done() {
				p.errorAt(start, "unexpected tokens after extension name")
			}
			end = next
			prevSep = -1
			c.next()
		default:
			if prevSep < 0 {
				done = true
				continue
			}
			p.errorAt(next, "unexpected token after qualified name")
			end = prevSep
			done = true
		}
	}
	return f.makePath(start, end)
}

// exprPlace says where an expression is parsed: inside an array or a dict
// it may be a `key: value` field.
type exprPlace uint8

const (
	_ exprPlace = iota
	inNone
	inArray
	inDict
)

func (p *parser) parseExpr(c *cursor, where exprPlace) *Expr {
	return p.parseExprInfix(c, where, nil, 0)
}

func (p *parser) parseExprInfix(c *cursor, where exprPlace, lhs *Expr, prec int) *Expr {
	f := p.f
	if lhs == nil {
		lhs = p.parseExprPrefix(c, where)
		if lhs == nil || c.done() {
			return lhs
		}
	}
	next := p.peekTokenExpr(c)
	if f.isIdent(next) {
		clone := c.clone()
		clone.next()
		after := clone.peek()
		if f.Is(after, "=") || f.Is(after, ":") || f.isBraces(after) || f.Is(after, "<") || f.isBrackets(after) {
			return lhs
		}
	}
	switch prec {
	case 0:
		if where == inArray || where == inDict {
			switch {
			case f.Is(next, "="):
				p.errorAt(next, "unexpected `=` in expression")
				fallthrough
			case f.Is(next, ":"):
				colon := c.next()
				return &Expr{Kind: ExprField, Tok: colon, X: lhs, Y: p.parseExprInfix(c, where, nil, prec+1)}
			case f.isBraces(next), f.Is(next, "<"), f.isBrackets(next):
				if lhs.Kind == ExprField || where == inArray {
					break
				}
				return &Expr{Kind: ExprField, Tok: -1, X: lhs, Y: p.parseExprInfix(c, where, nil, prec+1)}
			}
		}
		return p.parseExprInfix(c, where, lhs, prec+1)
	case 1:
		if f.Is(next, "to") && f.isIdent(next) {
			to := c.next()
			return &Expr{Kind: ExprRange, Tok: to, X: lhs, Y: p.parseExprInfix(c, inNone, nil, prec)}
		}
		return p.parseExprInfix(c, where, lhs, prec+1)
	}
	return lhs
}

func (p *parser) parseExprPrefix(c *cursor, where exprPlace) *Expr {
	f := p.f
	next := p.peekTokenExpr(c)
	switch {
	case next < 0:
		return nil
	case f.Is(next, "-"):
		c.next()
		var inner *Expr
		if p.enterExpr(next) {
			inner = p.parseExprPrefix(c, inNone)
		} else {
			for f.Is(c.peek(), "-") {
				c.next()
			}
			inner = p.parseExprSolo(c, inNone)
		}
		p.exprDepth--
		return &Expr{Kind: ExprPrefixed, Tok: next, X: inner}
	}
	return p.parseExprSolo(c, where)
}

func (p *parser) parseExprSolo(c *cursor, where exprPlace) *Expr {
	f := p.f
	next := p.peekTokenExpr(c)
	switch {
	case next < 0:
		return nil
	case f.isString(next), f.isNumber(next):
		c.next()
		return &Expr{Kind: ExprLiteral, Tok: next, Last: f.jump(next)}
	case f.canStartPath(next):
		return &Expr{Kind: ExprPath, Path: p.parsePath(c)}
	case f.isBraces(next), f.Is(next, "<"), f.isBrackets(next):
		body := c.next()
		in := inDict
		kind := ExprDict
		if f.isBrackets(body) {
			in, kind = inArray, ExprArray
		}
		angles := f.Is(body, "<")
		e := &Expr{Kind: kind, Tok: body, Close: -1}
		if !angles {
			e.Close = int(f.match[body])
		}
		if !p.enterExpr(body) {
			p.exprDepth--
			if angles {
				p.skipAngles(c, body, e)
			}
			return e
		}
		children := c
		if !angles {
			children = p.childCursor(body)
		}
		d := delimitedSpec{
			delims:   []string{",", ";"},
			exhaust:  !angles,
			trailing: true,
			start:    f.canStartExpr,
			stop:     func(t int) bool { return angles && f.Is(t, ">") },
		}
		if in == inArray {
			d.delims = []string{","}
			d.required = true
			d.trailing = false
		}
		delimited(p, children, d, func(c *cursor) (*Expr, bool) {
			el := p.parseExpr(c, in)
			return el, el != nil
		}, func(el *Expr, sep int) bool {
			if in == inDict && el.Kind != ExprField {
				p.errorAt(el.First(), "unexpected expression, expected a message field")
				el = &Expr{Kind: ExprField, Tok: -1, Y: el}
			}
			e.Elems = append(e.Elems, *el)
			e.Seps = append(e.Seps, sep)
			return true
		})
		if angles && f.Is(c.peek(), ">") {
			e.Close = c.next()
			f.fuse(body, e.Close)
		}
		p.exprDepth--
		return e
	}
	p.errorAt(next, "unexpected token, expected an expression")
	return nil
}

func (p *parser) enterExpr(tok int) bool {
	p.exprDepth++
	if p.exprDepth <= maxExpressionNestingDepth {
		return true
	}
	if p.exprDepth == maxExpressionNestingDepth+1 {
		p.errorAt(tok, "expression nesting depth exceeded")
	}
	return false
}

func (p *parser) skipAngles(c *cursor, open int, e *Expr) {
	f := p.f
	depth := 1
	for !c.done() {
		switch {
		case f.Is(c.peek(), "<"):
			depth++
		case f.Is(c.peek(), ">"):
			depth--
		}
		tok := c.next()
		if depth == 0 {
			e.Close = tok
			f.fuse(open, tok)
			return
		}
	}
}

func (p *parser) peekTokenExpr(c *cursor) int {
	next := c.peek()
	if next < 0 {
		p.errorAtOffset(c.clone().seekToEnd(), "unexpected end of input, expected an expression")
	}
	return next
}

// makePath builds the path whose tokens run from start to end, with the
// components protocompile's Path.Components yields.
func (f *File) makePath(start, end int) Path {
	if start < 0 {
		return Path{}
	}
	path := Path{first: start, last: end}
	c := &cursor{f: f, pos: start, end: f.Len()}
	sep := -1
	for tok := c.next(); tok >= 0 && tok <= end; tok = c.next() {
		if f.Is(tok, ".") || f.Is(tok, "/") {
			if sep >= 0 {
				path.Components = append(path.Components, PathComponent{Sep: sep, Name: -1, Close: -1})
			}
			sep = tok
			continue
		}
		pc := PathComponent{Sep: sep, Name: tok, Close: -1}
		if f.isParens(tok) || f.isBrackets(tok) || f.isBraces(tok) || f.isString(tok) && f.match[tok] > int32(tok) {
			// Like PathComponent.AsExtension, any fused token is an
			// extension component; only parentheses are legal there. The
			// interior strings of a compound string are its path, so
			// "a" "b" "c" prints whole and "a" "b" as "a", like buf.
			pc.Close = int(f.match[tok])
			inner := f.makeChildrenPath(tok)
			pc.Ext = &inner
		}
		path.Components = append(path.Components, pc)
		sep = -1
	}
	if sep >= 0 {
		path.Components = append(path.Components, PathComponent{Sep: sep, Name: -1, Close: -1})
	}
	return path
}

// makeChildrenPath is protocompile's PathComponent.AsExtension: the path
// spanning all tokens inside the parentheses.
func (f *File) makeChildrenPath(parens int) Path {
	rest := (&cursor{f: f}).children(parens).rest()
	if len(rest) == 0 {
		return Path{}
	}
	return f.makePath(rest[0], rest[len(rest)-1])
}

// splitPath is protocompile's Path.Split.
func (f *File) splitPath(path Path, n int) (prefix, suffix Path) {
	if path.IsZero() {
		return Path{}, Path{}
	}
	if n >= len(path.Components) {
		return path, Path{}
	}
	prev, pc := path.Components[n-1], path.Components[n]
	prefixEnd := prev.Name
	if prefixEnd < 0 {
		prefixEnd = prev.Sep
	}
	suffixStart := pc.Sep
	if suffixStart < 0 {
		suffixStart = pc.Name
	}
	return f.makePath(path.first, prefixEnd), f.makePath(suffixStart, path.last)
}

// pathAsIdent returns the identifier a path consists of, -1 otherwise.
func (f *File) pathAsIdent(path Path) int {
	if path.IsZero() || path.first != path.last || !f.isIdent(path.first) {
		return -1
	}
	return path.first
}

// removePrefixes returns the type under all prefixes, nil for nil.
func (t *Type) removePrefixes() *Type {
	for t != nil && t.Kind == TypePrefixed {
		t = t.Inner
	}
	return t
}

// first returns the first token of a type.
func (t *Type) first(f *File) int {
	if t == nil {
		return -1
	}
	if t.Kind == TypePrefixed {
		return t.Prefix
	}
	return t.Path.First()
}

// first returns the first token of a definition header (protocompile's
// DeclDef span start), -1 when it has none.
func (h *Header) first(f *File) int {
	starts := []int{h.Type.first(f), h.Name.First()}
	if h.Inputs != nil {
		starts = append(starts, h.Inputs.Open)
	}
	starts = append(starts, h.Returns, h.Eq, h.Value.First())
	if h.Options != nil {
		starts = append(starts, h.Options.Open)
	}
	starts = append(starts, h.Semi)
	best := -1
	for _, s := range starts {
		if s >= 0 && (best < 0 || s < best) {
			best = s
		}
	}
	return best
}

// headerEnd returns the last token of a declaration without a body.
func (f *File) headerEnd(h *Header, start int) int {
	last := start
	see := func(i int) {
		if i >= 0 {
			last = max(last, f.jump(i))
		}
	}
	see(h.Keyword)
	for _, m := range h.Modifiers {
		see(m)
	}
	if h.Type != nil {
		see(h.Type.first(f))
		if base := h.Type.removePrefixes(); base != nil {
			see(base.Path.Last())
			if base.Args != nil {
				see(base.Args.Open)
				see(base.Args.Close)
				for _, a := range base.Args.Types {
					see(a.Path.Last())
				}
			}
		}
	}
	see(h.Name.Last())
	if h.Inputs != nil {
		see(h.Inputs.Open)
	}
	see(h.Returns)
	if h.Outputs != nil {
		see(h.Outputs.Open)
		for _, t := range h.Outputs.Types {
			see(t.Path.Last())
		}
	}
	see(h.Eq)
	see(exprLast(f, h.Value))
	for i := range h.Ranges {
		see(exprLast(f, &h.Ranges[i]))
	}
	if h.Options != nil {
		see(h.Options.Open)
	}
	see(h.Semi)
	return last
}

// exprLast returns the last token of an expression.
func exprLast(f *File, e *Expr) int {
	if e == nil {
		return -1
	}
	switch e.Kind {
	case ExprLiteral:
		return e.Last
	case ExprPath:
		return e.Path.Last()
	case ExprPrefixed:
		if e.X == nil {
			return e.Tok
		}
		return exprLast(f, e.X)
	case ExprRange, ExprField:
		if last := exprLast(f, e.Y); last >= 0 {
			return last
		}
		if e.Tok >= 0 {
			return e.Tok
		}
		return exprLast(f, e.X)
	case ExprArray, ExprDict:
		if e.Close >= 0 {
			return e.Close
		}
		last := e.Tok
		for i := range e.Elems {
			last = max(last, exprLast(f, &e.Elems[i]))
		}
		for _, s := range e.Seps {
			last = max(last, s)
		}
		return last
	}
	return -1
}

// classify sets Def, Keyword and Prefixes of a definition like
// protocompile's DeclDef.Classify and KeywordToken.
func (h *Header) classify(f *File) {
	h.Keyword = -1
	h.Prefixes = nil
	mods := false
	ty := h.Type
	for ty != nil && ty.Kind == TypePrefixed {
		mods = true
		h.Prefixes = append(h.Prefixes, ty.Prefix)
		ty = ty.Inner
	}
	if ty != nil && ty.Kind == TypePath {
		if id := f.pathAsIdent(ty.Path); id >= 0 {
			switch string(f.Text(id)) {
			case "option":
				if !mods {
					h.Keyword = id
				}
			case "rpc":
				if h.Inputs != nil || h.Returns >= 0 || h.Outputs != nil {
					h.Keyword = id
				}
			case "message", "enum", "service", "extend", "oneof", "group":
				if h.hasBody {
					h.Keyword = id
				}
			}
		}
	}
	switch {
	case h.Corrupt:
		h.Def = DefInvalid
	case h.Keyword >= 0:
		h.Def = defKinds[string(f.Text(h.Keyword))]
	case h.Type == nil:
		h.Def = DefEnumValue
	default:
		h.Def = DefField
	}
}

var defKinds = map[string]DefKind{
	"message": DefMessage,
	"enum":    DefEnum,
	"service": DefService,
	"extend":  DefExtend,
	"oneof":   DefOneof,
	"group":   DefGroup,
	"rpc":     DefMethod,
	"option":  DefOption,
}
