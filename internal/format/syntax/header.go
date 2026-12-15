package syntax

// The typed header of a declaration follows the grammar of protocompile's
// experimental parser (parse_decl.go, parse_def.go, parse_expr.go,
// parse_path.go, parse_type.go) closely enough that its printer can be
// ported construct by construct. Token fields hold token indices; -1 means
// the token is absent. Comments are not part of the typed tree: they stay in
// the token stream and are attached by the printer.

// Path is a possibly qualified name: components separated by `.` or `/`,
// each an identifier or a parenthesized extension name.
type Path struct {
	Components []PathComponent
	// first and last are the token range the path was parsed from.
	first, last int
}

// Absolute reports whether the path starts with a separator.
func (p Path) Absolute() bool {
	return !p.IsZero() && p.Components[0].Sep >= 0
}

// PathComponent is one component of a path.
type PathComponent struct {
	// Sep is the `.` or `/` before the component, -1 for none.
	Sep int
	// Name is the identifier or the `(` of an extension name, -1 when a
	// separator is not followed by a name.
	Name int
	// Ext is the name inside the parentheses of an extension component.
	Ext *Path
	// Close is the `)` of an extension component.
	Close int
}

// IsZero reports whether the path has no components.
func (p Path) IsZero() bool { return len(p.Components) == 0 }

// First returns the first token of the path, -1 for an empty path.
func (p Path) First() int {
	if p.IsZero() {
		return -1
	}
	c := p.Components[0]
	if c.Sep >= 0 {
		return c.Sep
	}
	return c.Name
}

// Last returns the token carrying the path's trailing comments: the last
// identifier, the `)` of a final extension component, or a dangling
// separator; -1 for an empty path.
func (p Path) Last() int {
	last := -1
	for _, c := range p.Components {
		switch {
		case c.Ext != nil:
			last = c.Close
		case c.Name >= 0:
			last = c.Name
		case c.Sep >= 0:
			last = c.Sep
		}
	}
	return last
}

// TypeKind classifies a type.
type TypeKind uint8

const (
	// TypePath is a named type such as `int32` or `.foo.Bar`.
	_ TypeKind = iota
	TypePath
	// TypePrefixed is a type with a label or `stream` before it.
	TypePrefixed
	// TypeGeneric is `map<K, V>`.
	TypeGeneric
)

// Type is the type of a field or of an rpc input or output.
type Type struct {
	Kind TypeKind
	// Prefix is the label of a prefixed type.
	Prefix int
	// Inner is the prefixed type.
	Inner *Type
	// Path is the name of a path or generic type.
	Path Path
	// Args are the arguments of a generic type.
	Args *TypeList
}

// TypeList is a bracketed, comma-separated list of types: generic arguments
// or an rpc input or output.
type TypeList struct {
	// Open and Close are the brackets; Close is -1 when a generic's `>` is
	// missing.
	Open, Close int
	Types       []Type
	// Commas[i] separates Types[i] and Types[i+1].
	Commas []int
}

// ExprKind classifies an expression.
type ExprKind uint8

const (
	// ExprLiteral is a number or a string; adjacent strings form one
	// compound literal.
	_ ExprKind = iota
	ExprLiteral
	// ExprPath is an identifier or a qualified name.
	ExprPath
	// ExprPrefixed is `-` followed by an expression.
	ExprPrefixed
	// ExprRange is `a to b`.
	ExprRange
	// ExprArray is `[a, b]`.
	ExprArray
	// ExprDict is a message literal `{...}` or `<...>`.
	ExprDict
	// ExprField is a message literal field `key: value` or `key {...}`.
	ExprField
)

// Expr is a value expression.
type Expr struct {
	Kind ExprKind
	// Tok is the literal (its first string when compound), the `-` of a
	// prefixed expression, the `to` of a range, the open bracket of an
	// array or dict, or the `:` of a field (-1 when omitted).
	Tok int
	// Last is the last string of a literal; equal to Tok unless compound.
	Last int
	// Close is the close bracket of an array or dict, -1 when an angle
	// dict's `>` is missing.
	Close int
	// Path is the value of a path expression.
	Path Path
	// X is the operand of a prefixed expression, the start of a range or
	// the key of a field; Y is the end of a range or the value of a field.
	// Any of them may be nil when missing from a broken source.
	X, Y *Expr
	// Elems are the elements of an array or the fields of a dict.
	Elems []Expr
	// Seps[i] is the separator after Elems[i], -1 for none.
	Seps []int
}

// IsCompound reports whether a literal consists of several adjacent strings.
func (e *Expr) IsCompound() bool { return e.Kind == ExprLiteral && e.Last != e.Tok }

// LastToken returns the token carrying the expression's trailing comments,
// -1 for a field or a missing expression.
func (e *Expr) LastToken() int {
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
		return e.X.LastToken()
	case ExprArray, ExprDict:
		return e.Close
	}
	return -1
}

// First returns the first token of the expression, -1 when it has none.
func (e *Expr) First() int {
	if e == nil {
		return -1
	}
	switch e.Kind {
	case ExprLiteral, ExprPrefixed, ExprArray, ExprDict:
		return e.Tok
	case ExprPath:
		return e.Path.First()
	case ExprRange:
		return e.X.First()
	case ExprField:
		if e.X != nil {
			return e.X.First()
		}
		if e.Tok >= 0 {
			return e.Tok
		}
		return e.Y.First()
	}
	return -1
}

// FirstToken returns the first token of a literal or path expression, -1
// otherwise.
func (e *Expr) FirstToken() int {
	if e == nil {
		return -1
	}
	switch e.Kind {
	case ExprLiteral:
		return e.Tok
	case ExprPath:
		return e.Path.First()
	}
	return -1
}

// CompactOptions is `[name = value, ...]` after a field, enum value, range
// or other declaration.
type CompactOptions struct {
	Open, Close int
	Entries     []OptionEntry
	// Commas[i] separates Entries[i] and Entries[i+1].
	Commas []int
}

// OptionEntry is one `name = value` entry of compact options.
type OptionEntry struct {
	Path  Path
	Eq    int
	Value *Expr
}

// DefKind classifies a DeclDef or DeclOption declaration.
type DefKind uint8

const (
	// DefField is `[label] type name = tag [options];`.
	_ DefKind = iota
	DefField
	// DefEnumValue is `NAME = number [options];`.
	DefEnumValue
	// DefMessage, DefEnum, DefService, DefOneof and DefExtend are
	// `keyword name { ... }`.
	DefMessage
	DefEnum
	DefService
	DefOneof
	DefExtend
	// DefGroup is `label group Name = tag [options] { ... }`.
	DefGroup
	// DefMethod is `rpc Name(In) returns (Out) { ... }` or `;`.
	DefMethod
	// DefOption is `option name = value;`.
	DefOption
	// DefInvalid is a definition protocompile marked corrupt: it is not
	// interpretable as any specific kind of definition.
	DefInvalid
)

// Header is the typed form of a declaration without its body. Definitions
// keep protocompile's DeclDef shape (type, name, signature, value, options)
// and are classified from it like DeclDef.Classify; Keyword and Prefixes are
// derived from the type for printing.
type Header struct {
	Def DefKind
	// Keyword is the leading keyword (syntax, edition, package, import,
	// option, reserved, extensions, message, enum, service, oneof, extend,
	// group, rpc), -1 for fields and enum values.
	Keyword int
	// Prefixes are the modifiers before a keyword definition (export,
	// local, or the label of a group).
	Prefixes []int
	// Modifiers are the import modifiers (public, weak, option).
	Modifiers []int
	// Type is the type of a field.
	Type *Type
	// Name is the declared name, the package name, the option name or the
	// extendee.
	Name Path
	// Inputs, Returns and Outputs form an rpc signature. Outputs has no
	// brackets (Open is -1) for a return type written without parentheses.
	Inputs  *TypeList
	Returns int
	Outputs *TypeList
	// Eq is the `=` before Value, -1 when absent.
	Eq int
	// Value is the syntax or edition value, the import path, the option
	// value or the field or enum value number.
	Value *Expr
	// Ranges and RangeCommas are the items of a reserved or extensions
	// declaration.
	Ranges      []Expr
	RangeCommas []int
	Options     *CompactOptions
	// Semi is the terminating `;`, -1 when absent.
	Semi int
	// hasBody reports that the definition has a body.
	hasBody bool
	// Corrupt reports that the definition is not interpretable as any
	// specific kind of definition (protocompile's DeclDef.IsCorrupt).
	Corrupt bool
}
