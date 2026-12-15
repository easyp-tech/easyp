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

import (
	"bytes"
	"unicode/utf8"
)

// Partial port of protocompile experimental/parser legalize_*.go
// (Apache-2.0, Buf Technologies) at the reference commit. Formatting needs
// two things from it: which definitions are corrupt (MarkCorrupt), because
// buf rejects a file whose top-level definition is corrupt and prints
// corrupt definitions differently, and the position of the first error buf
// prints for a rejected file. The checks ported here are those that mark
// definitions corrupt and those whose errors can precede them; semantic
// checks that never come first in a rejected file are left out. The corrupt
// definitions and the first error must be those protocompile reports at the
// reference commit.

// noun is protocompile's taxa noun for a scope or a definition: the scope a
// declaration is parsed in and what legalization checks it against.
type noun uint8

const (
	_ noun = iota
	nounTopLevel
	nounMessage
	nounEnum
	nounService
	nounExtend
	// nounField is a field, and the body of a group while parsing.
	nounField
	nounOneof
	nounGroup
	nounEnumValue
	nounMethod
	nounOption
	// nounDef is the body of any other definition while parsing.
	nounDef
)

// validDefParents is protocompile's validDefParents table.
var validDefParents = map[DefKind][]noun{
	DefMessage:   {nounTopLevel, nounMessage, nounGroup},
	DefEnum:      {nounTopLevel, nounMessage, nounGroup},
	DefService:   {nounTopLevel},
	DefExtend:    {nounTopLevel, nounMessage, nounGroup},
	DefField:     {nounMessage, nounGroup, nounExtend, nounOneof},
	DefOneof:     {nounMessage, nounGroup},
	DefGroup:     {nounMessage, nounGroup, nounExtend, nounOneof},
	DefEnumValue: {nounEnum},
	DefMethod:    {nounService},
	DefOption:    {nounTopLevel, nounMessage, nounEnum, nounService, nounOneof, nounGroup, nounMethod},
}

var defNouns = map[DefKind]noun{
	DefMessage:   nounMessage,
	DefEnum:      nounEnum,
	DefService:   nounService,
	DefExtend:    nounExtend,
	DefField:     nounField,
	DefOneof:     nounOneof,
	DefGroup:     nounGroup,
	DefEnumValue: nounEnumValue,
	DefMethod:    nounMethod,
	DefOption:    nounOption,
	DefInvalid:   nounDef,
}

// syntaxMode is protocompile's syntax.Syntax: the values of
// google.protobuf.Edition, ordered like editions.
type syntaxMode int32

const (
	syntaxUnknown     syntaxMode = 0
	syntaxProto2      syntaxMode = 998
	syntaxProto3      syntaxMode = 999
	syntaxEdition2023 syntaxMode = 1000
	syntaxEdition2024 syntaxMode = 1001
	syntaxEdition2026 syntaxMode = 1002
)

var syntaxModes = map[string]syntaxMode{
	"proto2": syntaxProto2,
	"proto3": syntaxProto3,
	"2023":   syntaxEdition2023,
	"2024":   syntaxEdition2024,
	"2026":   syntaxEdition2026,
}

func (s syntaxMode) isEdition() bool { return s >= syntaxEdition2023 }

// legalize ports legalizeFile.
func (p *parser) legalize() {
	f := p.f
	first := -1
	for i := range f.Decls {
		if k := f.Decls[i].Kind; k == DeclSyntax || k == DeclEdition {
			p.legalizeSyntax(i, &first)
		}
	}
	if p.syntax == syntaxUnknown {
		p.syntax = syntaxProto2
	}
	pkg := -1
	for i := range f.Decls {
		d := &f.Decls[i]
		switch d.Kind {
		case DeclSyntax, DeclEdition:
		case DeclPackage:
			p.legalizePackage(i, &pkg)
		case DeclImport:
			p.legalizeImport(d)
		default:
			p.legalizeDecl(nounTopLevel, false, d)
		}
	}
	for _, d := range f.Decls {
		if d.Header != nil && d.Header.Corrupt {
			f.corrupt = true
		}
	}
}

// rejectCompactOptions reports compact options on a declaration that takes
// none.
func (p *parser) rejectCompactOptions(h *Header) {
	if h.Options != nil {
		p.errorAt(h.Options.Open, "unexpected compact options")
	}
}

func (p *parser) legalizeSyntax(idx int, first *int) {
	f := p.f
	d := &f.Decls[idx]
	h := d.Header
	switch {
	case *first >= 0:
		p.errorAt(d.Start, "unexpected syntax or edition declaration")
		return
	case idx > 0:
		p.errorAt(d.Start, "the syntax or edition declaration must come first")
		*first = idx
		return
	}
	*first = idx
	p.rejectCompactOptions(h)
	expr := h.Value
	var name string
	switch {
	case expr == nil:
		return
	case expr.Kind == ExprLiteral && f.isString(expr.Tok):
		name = f.stringValue(expr.Tok, expr.Last)
	case expr.Kind == ExprLiteral || expr.Kind == ExprPath:
		name = string(f.src[f.ts.Starts[expr.First()]:f.tokenEnd(exprLast(f, expr))])
	default:
		p.errorAt(expr.First(), "unexpected expression, expected a string")
		return
	}
	value, valid := syntaxModes[name]
	if !valid {
		p.errorAt(expr.First(), "unrecognized syntax or edition value")
	} else {
		if value.isEdition() && d.Kind == DeclSyntax {
			p.errorAt(h.Keyword, "editions must use the `edition` keyword")
		}
		if !value.isEdition() && d.Kind == DeclEdition {
			p.errorAt(h.Keyword, "this value must use the `syntax` keyword")
		}
		if expr.Kind != ExprLiteral || !f.isString(expr.Tok) {
			p.errorAt(expr.First(), "the value must be a string literal")
		}
	}
	if p.syntax == syntaxUnknown {
		p.syntax = value
	}
}

// stringValue returns the value of the adjacent strings first..last with
// their escapes decoded.
func (f *File) stringValue(first, last int) string {
	var out []byte
	for i := first; i <= last; i++ {
		if !f.isString(i) {
			continue
		}
		text := f.Text(i)
		q := bytes.IndexAny(text, `"'`)
		if q < 0 || len(text) < q+2 {
			continue
		}
		quote := 1
		if bytes.HasPrefix(text[q:], []byte{text[q], text[q], text[q]}) && len(text) >= q+6 {
			quote = 3
		}
		body := text[q+quote:]
		if bytes.HasSuffix(body, text[q:q+quote]) {
			body = body[:len(body)-quote]
		}
		out = appendUnescaped(out, body)
	}
	return string(out)
}

// appendUnescaped decodes the escapes protocompile accepts in strings.
func appendUnescaped(out, body []byte) []byte {
	for i := 0; i < len(body); i++ {
		c := body[i]
		if c != '\\' || i+1 >= len(body) {
			out = append(out, c)
			continue
		}
		i++
		digits := func(base, maxDigits int) (int, bool) {
			v, n := 0, 0
			for n < maxDigits && i+1 < len(body) {
				d := digitValue(body[i+1])
				if d < 0 || d >= base {
					break
				}
				v = v*base + d
				i++
				n++
			}
			return v, n > 0
		}
		switch e := body[i]; e {
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case 'a':
			out = append(out, '\a')
		case 'b':
			out = append(out, '\b')
		case 'f':
			out = append(out, '\f')
		case 'v':
			out = append(out, '\v')
		case 'x', 'X':
			if v, ok := digits(16, 2); ok {
				out = append(out, byte(v))
			}
		case 'u':
			if v, ok := digits(16, 4); ok {
				out = utf8.AppendRune(out, rune(v))
			}
		case 'U':
			if v, ok := digits(16, 8); ok {
				out = utf8.AppendRune(out, rune(v))
			}
		case '0', '1', '2', '3', '4', '5', '6', '7':
			i--
			v, _ := digits(8, 3)
			out = append(out, byte(v))
		default:
			out = append(out, e)
		}
	}
	return out
}

func digitValue(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

func (f *File) tokenEnd(i int) uint32 {
	last := f.jump(i)
	return f.ts.Starts[last] + f.ts.Lens[last]
}

func (p *parser) legalizePackage(idx int, first *int) {
	f := p.f
	d := &f.Decls[idx]
	h := d.Header
	switch {
	case *first >= 0:
		p.errorAt(d.Start, "unexpected second package declaration")
		return
	case idx > 0 && (idx > 1 || f.Decls[0].Kind != DeclSyntax && f.Decls[0].Kind != DeclEdition):
		// protocompile only warns about a late package and stops there.
		return
	}
	*first = idx
	p.rejectCompactOptions(h)
	if h.Name.IsZero() {
		p.errorAt(d.Start, "missing path in package declaration")
	}
	p.legalizePath(h.Name, pathOptions{maxBytes: 512, maxComponents: 101})
}

func (p *parser) legalizeImport(d *Decl) {
	f := p.f
	h := d.Header
	p.rejectCompactOptions(h)
	expr := h.Value
	switch {
	case expr == nil:
		if h.Semi >= 0 {
			p.errorAt(d.Start, "missing import path")
		}
		return
	case expr.Kind != ExprLiteral || !f.isString(expr.Tok):
		p.errorAt(expr.First(), "unexpected import path, expected a string")
		return
	}
	isOption := false
	for i, mod := range h.Modifiers {
		if i > 0 {
			p.errorAt(mod, "unexpected second import modifier")
			continue
		}
		switch string(f.Text(mod)) {
		case "public":
		case "weak":
			if p.syntax >= syntaxEdition2024 {
				p.errorAt(mod, "`import weak` is not supported in this edition")
			}
		case "option":
			p.importOption = true
			isOption = true
			if p.syntax < syntaxEdition2024 {
				p.errorAt(mod, "`import option` is not supported before edition 2024")
			}
		default:
			p.errorAt(mod, "unexpected import modifier")
		}
	}
	if !isOption && p.importOption {
		p.errorAt(d.Start, "import after `import option`")
	}
}

type pathOptions struct {
	allowAbsolute, allowSlash, allowExts bool
	maxBytes, maxComponents              int
}

// legalizePath ports protocompile's legalizePath.
func (p *parser) legalizePath(path Path, opts pathOptions) bool {
	f := p.f
	ok := true
	bytes, components := 0, 0
	slash := -1
	for k, pc := range path.Components {
		if pc.Sep >= 0 {
			bytes += len(f.Text(pc.Sep))
		}
		if pc.Name >= 0 {
			bytes += int(f.tokenEnd(pc.Name) - f.ts.Starts[pc.Name])
		}
		components++
		if k == 0 && !opts.allowAbsolute && f.Is(pc.Sep, ".") {
			p.errorAt(path.First(), "unexpected absolute path")
			ok = false
			continue
		}
		if f.Is(pc.Sep, "/") {
			if !opts.allowSlash {
				p.errorAt(pc.Sep, "unexpected `/` in path")
				ok = false
				continue
			} else if slash >= 0 {
				p.errorAt(pc.Sep, "type URL can only contain a single `/`")
				ok = false
				continue
			}
			slash = pc.Sep
		}
		if pc.Ext != nil && !pc.Ext.IsZero() {
			if opts.allowExts {
				ok = p.legalizePath(*pc.Ext, pathOptions{allowAbsolute: true})
				if !ok {
					continue
				}
			} else {
				p.errorAt(pc.Name, "unexpected nested extension path")
				ok = false
				continue
			}
		}
	}
	if ok && (opts.maxBytes > 0 && bytes > opts.maxBytes || opts.maxComponents > 0 && components > opts.maxComponents) {
		p.errorAt(path.First(), "path is too large")
	}
	return ok
}

func (p *parser) legalizeDecl(parent noun, inOneof bool, d *Decl) {
	f := p.f
	switch d.Kind {
	case DeclImport:
		if parent != nounTopLevel {
			p.errorAt(d.Start, "unexpected import")
			return
		}
		p.legalizeImport(d)
	case DeclRange:
		valid := parent == nounMessage || parent == nounGroup ||
			parent == nounEnum && f.Is(d.Header.Keyword, "reserved")
		if !valid {
			p.errorAt(d.Start, "unexpected range")
		}
	case DeclBody:
		p.errorAt(d.Start, "unexpected definition body")
		for i := range d.Body.Decls {
			p.legalizeDecl(parent, inOneof, &d.Body.Decls[i])
		}
	case DeclDef, DeclOption:
		h := d.Header
		p.legalizeDef(parent, inOneof, d)
		what := defNouns[h.Def]
		if d.Body != nil {
			for i := range d.Body.Decls {
				p.legalizeDecl(what, what == nounOneof, &d.Body.Decls[i])
			}
		}
		if h.Corrupt {
			h.Def = DefInvalid
		}
	}
}

func (p *parser) legalizeDef(parent noun, inOneof bool, d *Decl) {
	f := p.f
	h := d.Header
	kind := h.Def
	start := h.first(f)
	if start < 0 {
		start = d.Start
	}
	valid := false
	for _, n := range validDefParents[kind] {
		valid = valid || n == parent
	}
	if !valid {
		p.errorAt(start, "unexpected definition here")
	}
	switch kind {
	case DefMessage, DefEnum, DefService, DefOneof, DefExtend:
		p.legalizeTypeDefLike(d, start)
	case DefField, DefEnumValue, DefGroup:
		p.legalizeFieldLike(d, start, inOneof)
	case DefOption:
		if h.Inputs != nil || h.Returns >= 0 || h.Outputs != nil {
			p.errorAt(signatureStart(h), "unexpected method signature")
		}
		if d.Body != nil {
			p.errorAt(d.Body.Open, "unexpected body in option")
		}
		p.rejectCompactOptions(h)
		p.legalizeOptionEntry(h, start)
	case DefMethod:
		p.legalizeMethod(d, start)
	}
}

// legalizeOptionEntry ports protocompile's legalizeOptionEntry for option
// declarations. Of legalizeValue only the checks on the top-level value are
// ported (an array, a `<...>` message literal) and, through
// legalizeLiterals, its number literals; other nested checks are not.
func (p *parser) legalizeOptionEntry(h *Header, start int) {
	f := p.f
	if h.Name.IsZero() {
		p.errorAt(start, "missing option setting path")
		return
	}
	p.legalizePath(h.Name, pathOptions{allowExts: true})
	switch v := h.Value; {
	case v == nil:
		p.errorAt(start, "missing option setting value")
	case v.Kind == ExprArray:
		p.errorAt(v.Tok, "unexpected array expression in option setting value")
	case v.Kind == ExprDict && f.Is(v.Tok, "<"):
		p.errorAt(v.Tok, "cannot use `<...>` for message expression here")
	}
	p.legalizeLiterals(nil, h.Value, true)
}

// legalizeLiterals ports the literal checks of protocompile's legalizeValue
// and legalizeLiteral: buf lexes binary, `0o` octal and hexadecimal float
// literals, `u` suffixes, digit separators and string prefixes, and reports
// them only in the values it legalizes. Like legalizeValue, it skips the
// elements of an array that is an option's whole value or nested in another
// array.
func (p *parser) legalizeLiterals(parent, e *Expr, option bool) {
	if e == nil {
		return
	}
	switch e.Kind {
	case ExprLiteral:
		p.legalizeLiteral(e.Tok)
	case ExprArray:
		if parent == nil && option || parent != nil && parent.Kind == ExprArray {
			return
		}
		for i := range e.Elems {
			p.legalizeLiterals(e, &e.Elems[i], option)
		}
	case ExprDict:
		for i := range e.Elems {
			kv := &e.Elems[i]
			if kv.Kind != ExprField {
				continue
			}
			if kv.X != nil && kv.X.Kind == ExprLiteral {
				p.legalizeLiteral(kv.X.Tok)
			}
			p.legalizeLiterals(kv, kv.Y, option)
		}
	case ExprRange, ExprField:
		// protocompile's legalizeValue accepts no other kind of value.
		p.errorAt(e.First(), "unexpected expression")
	}
}

// legalizeLiteral reports a number literal or a string prefix Protobuf does
// not have.
func (p *parser) legalizeLiteral(tok int) {
	if p.f.isString(tok) {
		if len(stringPrefix(p.f.Text(tok))) > 0 {
			p.errorAt(tok, "unrecognized prefix for string literal")
		}
		return
	}
	if !p.f.isNumber(tok) {
		return
	}
	text := string(p.f.Text(tok))
	n, ok := lexNumber(text)
	switch {
	case !ok:
	case !n.protobufBase():
		p.errorAt(tok, "unsupported base for number literal")
	case n.suffix != "":
		p.errorAtOffset(p.f.ts.Starts[tok]+uint32(len(text)-len(n.suffix)), "unrecognized suffix for number literal")
	case n.separators:
		p.errorAt(tok, "number literal contains underscores")
	}
}

func signatureStart(h *Header) int {
	if h.Inputs != nil && h.Inputs.Open >= 0 {
		return h.Inputs.Open
	}
	if h.Returns >= 0 {
		return h.Returns
	}
	if h.Outputs != nil && len(h.Outputs.Types) > 0 {
		return h.Outputs.Types[0].Path.First()
	}
	return -1
}

func (p *parser) nameIsIdent(h *Header) bool { return p.f.pathAsIdent(h.Name) >= 0 }

func (p *parser) legalizeTypeDefLike(d *Decl, start int) {
	f := p.f
	h := d.Header
	switch {
	case h.Name.IsZero():
		h.Corrupt = true
		p.errorAt(start, "missing name")
	case h.Def == DefExtend:
		p.legalizePath(h.Name, pathOptions{allowAbsolute: true})
	case !p.nameIsIdent(h):
		h.Corrupt = true
		at := h.Name.First()
		for _, c := range h.Name.Components {
			if c.Sep >= 0 {
				at = c.Sep
				break
			}
		}
		p.errorAt(at, "unexpected name, expected a single identifier")
	}
	for _, mod := range h.Prefixes {
		isType := h.Def == DefMessage || h.Def == DefEnum
		if isType && f.isTypeModifier(mod) {
			if p.syntax < syntaxEdition2024 {
				p.errorAt(mod, "modifier not available")
			}
			continue
		}
		p.errorAt(mod, "unexpected modifier")
	}
	if h.Eq >= 0 || h.Value != nil {
		at := h.Eq
		if at < 0 {
			at = h.Value.First()
		}
		p.errorAt(at, "unexpected value")
	}
	if h.Inputs != nil || h.Returns >= 0 || h.Outputs != nil {
		p.errorAt(signatureStart(h), "unexpected method signature")
	}
	if d.Body == nil {
		p.errorAt(start, "missing body")
	}
	p.rejectCompactOptions(h)
}

func (p *parser) legalizeFieldLike(d *Decl, start int, inOneof bool) {
	h := d.Header
	if h.Name.IsZero() {
		h.Corrupt = true
		p.errorAt(start, "missing name")
	} else if !p.nameIsIdent(h) {
		h.Corrupt = true
		p.errorAt(h.Name.First(), "unexpected name, expected an identifier")
	}
	if h.Value == nil {
		p.errorAt(start, "missing tag")
	}
	p.legalizeLiterals(nil, h.Value, false)
	if h.Inputs != nil || h.Returns >= 0 || h.Outputs != nil {
		p.errorAt(signatureStart(h), "unexpected method signature")
	}
	switch h.Def {
	case DefGroup:
		if d.Body == nil {
			p.errorAt(start, "missing body")
		}
	case DefField, DefEnumValue:
		if d.Body != nil {
			p.errorAt(d.Body.Open, "unexpected body")
		}
	}
	if h.Options != nil {
		for _, entry := range h.Options.Entries {
			if !entry.Path.IsZero() {
				p.legalizeLiterals(nil, entry.Value, true)
			}
		}
	}
	if (h.Def == DefField || h.Def == DefGroup) && h.Type != nil {
		p.legalizeFieldType(h.Type, true, -1, inOneof)
	}
}

// legalizeFieldType ports protocompile's legalizeFieldType. mod is the
// modifier already seen on the way to ty, -1 for none.
func (p *parser) legalizeFieldType(ty *Type, topLevel bool, mod int, inOneof bool) {
	f := p.f
	switch ty.Kind {
	case TypePath:
		if topLevel && p.syntax == syntaxProto2 && !inOneof {
			p.errorAt(ty.first(f), "unexpected type name, expected a label")
		}
		p.legalizePath(ty.Path, pathOptions{allowAbsolute: true})
	case TypePrefixed:
		p.legalizeFieldModifier(ty.Prefix, mod, inOneof)
		if mod < 0 {
			mod = ty.Prefix
		}
		inner := ty.Inner
		if inner != nil && (inner.Kind == TypePath || inner.Kind == TypePrefixed) {
			p.legalizeFieldType(inner, false, mod, inOneof)
		} else {
			p.errorAt(inner.first(f), "unexpected type after modifier")
		}
	case TypeGeneric:
		p.legalizeMapType(ty, inOneof)
	}
}

// legalizeFieldModifier checks the modifier at tok of a field type, mod being
// a modifier before it or -1.
func (p *parser) legalizeFieldModifier(tok, mod int, inOneof bool) {
	f := p.f
	switch {
	case mod >= 0:
		p.errorAt(tok, "multiple modifiers on field type")
	case inOneof:
		p.errorAt(tok, "unexpected modifier in oneof")
	case f.Is(tok, "required"):
		if p.syntax != syntaxProto2 {
			p.errorAt(tok, "unexpected required modifier")
		}
	case f.Is(tok, "optional"):
		if p.syntax.isEdition() {
			p.errorAt(tok, "unexpected optional modifier")
		}
	case f.Is(tok, "repeated"):
	default:
		p.errorAt(tok, "unexpected modifier on field")
	}
}

// legalizeMapType ports the generic type case of protocompile's
// legalizeFieldType.
func (p *parser) legalizeMapType(ty *Type, inOneof bool) {
	f := p.f
	switch {
	case ty.Path.first != ty.Path.last || !f.Is(ty.Path.first, "map"):
		p.errorAt(ty.Path.First(), "generic types other than map are not supported")
	case inOneof:
		p.errorAt(ty.first(f), "map fields are not allowed inside of a oneof")
	case ty.Args == nil:
	case len(ty.Args.Types) != 2:
		p.errorAt(ty.Args.Open, "expected exactly two type arguments")
	default:
		for i := range ty.Args.Types {
			arg := &ty.Args.Types[i]
			switch arg.Kind {
			case TypePath:
				p.legalizeFieldType(arg, false, -1, inOneof)
			case TypePrefixed:
				p.errorAt(arg.Prefix, "unexpected modifier in map type argument")
			default:
				p.errorAt(arg.first(f), "unexpected type in map type argument")
			}
		}
	}
}

// legalizeMethodParams ports the type count check and path legalization of
// protocompile's legalizeMethodParams; its modifier checks are not ported.
func (p *parser) legalizeMethodParams(list *TypeList) {
	if len(list.Types) != 1 {
		p.errorAt(list.Open, "expected exactly one type in method parameter list")
		return
	}
	if ty := list.Types[0]; ty.Kind == TypePath {
		p.legalizePath(ty.Path, pathOptions{allowAbsolute: true})
	}
}

func (p *parser) legalizeMethod(d *Decl, start int) {
	h := d.Header
	if h.Name.IsZero() {
		h.Corrupt = true
		p.errorAt(start, "missing name")
	} else if !p.nameIsIdent(h) {
		h.Corrupt = true
		p.errorAt(h.Name.First(), "unexpected name, expected an identifier")
	}
	if h.Eq >= 0 || h.Value != nil {
		at := h.Eq
		if at < 0 {
			at = h.Value.First()
		}
		p.errorAt(at, "unexpected value")
	}
	hasSig := h.Inputs != nil || h.Returns >= 0 || h.Outputs != nil
	switch {
	case !hasSig:
		h.Corrupt = true
		p.errorAt(start, "missing method signature")
	case h.Inputs == nil:
		h.Corrupt = true
		p.errorAt(h.Name.First(), "missing method inputs")
	default:
		p.legalizeMethodParams(h.Inputs)
	}
	if hasSig && h.Outputs != nil {
		p.legalizeMethodParams(h.Outputs)
	}
	if hasSig && h.Outputs == nil {
		h.Corrupt = true
		switch {
		case h.Returns >= 0:
			p.errorAt(h.Returns, "missing method outputs")
		case h.Inputs != nil:
			p.errorAt(h.Inputs.Open, "missing method outputs")
		default:
			p.errorAt(h.Name.First(), "missing method outputs")
		}
	}
	for _, mod := range h.Prefixes {
		p.errorAt(mod, "unexpected modifier")
	}
	p.rejectCompactOptions(h)
}
