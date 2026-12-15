package printer

import (
	"bytes"
	"cmp"
	"slices"

	"github.com/easyp-tech/easyprotoc/lexer"

	"github.com/easyp-tech/easyp/internal/format/syntax"
)

// canonicalOrder returns the file-level declarations in buf's canonical
// header order (protocompile sortFileDeclsForFormat): syntax or edition,
// package, imports, file options, then everything else in source order.
// Imports are sorted by path with `import option` last, options by name with
// plain names before extensions; the sort is stable, so duplicates keep their
// source order. srcIdx[i] is the source index of decls[i].
func canonicalOrder(f *syntax.File) (decls []syntax.Decl, srcIdx []int) {
	srcIdx = make([]int, len(f.Decls))
	for i := range srcIdx {
		srcIdx[i] = i
	}
	slices.SortStableFunc(srcIdx, func(i, j int) int {
		a, b := &f.Decls[i], &f.Decls[j]
		if c := cmp.Compare(rank(a.Kind), rank(b.Kind)); c != 0 {
			return c
		}
		switch a.Kind {
		case syntax.DeclImport:
			return compareImports(f, a, b)
		case syntax.DeclOption:
			return bytes.Compare(optionSortName(f, a), optionSortName(f, b))
		}
		return 0
	})
	decls = make([]syntax.Decl, len(srcIdx))
	for i, src := range srcIdx {
		decls[i] = f.Decls[src]
	}
	return decls, srcIdx
}

// compareImports orders non-option imports before `import option` ones, then
// by the raw text of the path literal, quotes included.
func compareImports(f *syntax.File, a, b *syntax.Decl) int {
	if c := cmp.Compare(isImportOption(f, a), isImportOption(f, b)); c != 0 {
		return c
	}
	return bytes.Compare(importPath(f, a), importPath(f, b))
}

// isImportOption returns 1 for an `import option` declaration (any of its
// modifiers is `option`, protocompile's DeclImport.IsOption) and 0 for any
// other import, so that it compares after them.
func isImportOption(f *syntax.File, d *syntax.Decl) int {
	for _, m := range d.Header.Modifiers {
		if f.Is(m, "option") {
			return 1
		}
	}
	return 0
}

// importPath returns the text of the first token of the import path when it
// is a literal (protocompile's importSortName), nil otherwise.
func importPath(f *syntax.File, d *syntax.Decl) []byte {
	if v := d.Header.Value; v != nil && v.Kind == syntax.ExprLiteral {
		return f.Text(v.Tok)
	}
	return nil
}

// optionSortName mirrors protocompile's optionSortName: "0" for a plain option
// or "1" for an extension option (its name starts with a non-empty `(...)`),
// followed by the canonical option name.
//
// A well-formed name written without whitespace, comments or unclosed
// parentheses around a name is its own canonical form. A well-formed name
// with whitespace or comments sorts as printed without its comments:
// ( foo . bar ).baz as "(foo.bar).baz" (deviation 6), also when other
// declarations of the file are broken. Otherwise protocompile's Path.Canonicalized keeps the
// identifiers and their separators and drops parenthesized components and
// separators without a name, so buf sorts ( foo . bar ).baz as ".baz".
func optionSortName(f *syntax.File, d *syntax.Decl) []byte {
	name := []byte{'0'}
	if d.Header.Name.IsZero() {
		return name
	}
	// The name's own tokens, like protocompile's Path.Span.
	start, end := d.Header.Name.First(), d.Header.Name.Last()+1
	if path := d.Header.Name; !path.IsZero() && path.Components[0].Ext != nil && !path.Components[0].Ext.IsZero() {
		// isExtensionOption: the first component is a parenthesized
		// name; empty parentheses are not an extension.
		name[0] = '1'
	}
	tight := wellFormed(d.Header.Name)
	// spaced reports whitespace or comments inside the name. buf then
	// sorts by the canonicalized path below but prints the name without
	// the whitespace, so its output sorts differently again. EasyP sorts
	// such a name by its printed tokens without comments instead
	// (deviation 6). Whether it does depends only on this name, so the
	// order is stable even when the rest of the file is broken.
	spaced := false
	for i := start; tight && i < end; i++ {
		if unrecognized(f, i) {
			tight = false
			break
		}
		if i > start && len(f.Gap(i)) > 0 {
			spaced = true
		}
		if f.IsComment(i) {
			spaced = true
			continue
		}
		m := f.Match(i)
		if !f.Is(i, "(") || m < 0 {
			continue
		}
		// Empty parentheses hold no extension name, so nothing inside
		// them is checked and they are kept as written, spaces included.
		// Unclosed parentheses around a name do not tightly wrap it, so
		// the path is not canonical.
		switch {
		case onlyTrivia(f, i+1, m):
			i = m
		case len(f.Text(m)) == 0:
			tight = false
		}
	}
	switch {
	case tight && spaced:
		for i := start; i < end; i++ {
			if !f.IsComment(i) {
				name = append(name, f.Text(i)...)
			}
		}
		return name
	case tight && !spaced:
		for i := start; i < end; i++ {
			if i > start {
				name = append(name, f.Gap(i)...)
			}
			name = append(name, f.Text(i)...)
		}
		return name
	}
	for _, c := range d.Header.Name.Components {
		if c.Name < 0 {
			continue
		}
		if c.Sep >= 0 {
			name = append(name, f.Text(c.Sep)...)
		}
		if f.Kind(c.Name) == lexer.KindIdent {
			name = append(name, f.Text(c.Name)...)
		}
	}
	return name
}

// wellFormed reports whether every component of path, also inside
// parentheses, has a name and every component after the first follows a
// separator, as protocompile's Path.isCanonical requires: `(00!)` is two
// components and a trailing `.` has no name.
func wellFormed(path syntax.Path) bool {
	for i, c := range path.Components {
		if c.Name < 0 || i > 0 && c.Sep < 0 || c.Ext != nil && !wellFormed(*c.Ext) {
			return false
		}
	}
	return true
}

// onlyTrivia reports whether the tokens from start to end, exclusive, are
// all comments or unrecognized bytes.
func onlyTrivia(f *syntax.File, start, end int) bool {
	for i := start; i < end; i++ {
		if !f.IsComment(i) && !unrecognized(f, i) {
			return false
		}
	}
	return true
}

// unrecognized reports a run of bytes the lexer did not recognize: it is
// skippable like a comment and never printed.
func unrecognized(f *syntax.File, i int) bool {
	return f.Kind(i) == lexer.KindError && len(f.Text(i)) > 0
}
