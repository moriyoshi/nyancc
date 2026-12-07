package cparse

import (
	"iter"
	"math/big"
	"sort"
	"sync"

	"github.com/nyanjit/nyancc/frontend/ctypes"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// SymbolKind says what a Symbol declares.
type SymbolKind uint8

const (
	// FunctionSymbol is a function (declared or defined).
	FunctionSymbol SymbolKind = iota + 1
	// ObjectSymbol is a file-scope variable.
	ObjectSymbol
	// TypedefSymbol is a typedef name.
	TypedefSymbol
	// EnumeratorSymbol is an enumeration constant at file scope.
	EnumeratorSymbol
	// TagSymbol is a named struct, union or enum tag at file scope.
	TagSymbol
)

func (k SymbolKind) String() string {
	switch k {
	case FunctionSymbol:
		return "function"
	case ObjectSymbol:
		return "object"
	case TypedefSymbol:
		return "typedef"
	case EnumeratorSymbol:
		return "enumerator"
	case TagSymbol:
		return "tag"
	}
	return "invalid"
}

// StorageClass is the storage class of a declaration as far as the front end
// keeps it: static, or external linkage declared (extern, or a function
// declaration without a body) versus defined here.
type StorageClass uint8

const (
	// StorageNone: a definition with external linkage and no storage class.
	StorageNone StorageClass = iota
	// StorageStatic: static (internal linkage).
	StorageStatic
	// StorageExtern: external linkage, declared but not defined in the unit.
	StorageExtern
)

func (c StorageClass) String() string { return [...]string{"", "static", "extern"}[c] }

// Linkage of an entity.
type Linkage uint8

const (
	// NoLinkage: typedefs, tags and enumerators.
	NoLinkage Linkage = iota
	InternalLinkage
	ExternalLinkage
)

func (l Linkage) String() string { return [...]string{"none", "internal", "external"}[l] }

// Attribute is an attribute as written: [[prefix::name(args)]] or
// __attribute__((name(args))).
type Attribute struct {
	Prefix string // "" for a standard attribute, "gnu", "nyancc", ...
	Name   string
	GNU    bool // spelled [[gnu::...]] or __attribute__
	// Args is the spelling of the argument tokens, separated by single spaces.
	Args string
	Pos  Position
}

// Function is what a function symbol adds to Symbol.
type Function struct {
	// Params has the parameter names of the definition or of the last
	// declaration that named them ("" for an unnamed one).
	Params   []ctypes.Param
	Result   ctypes.Type
	Variadic bool
	Noreturn bool
	// Inline is set when any declaration says inline.
	Inline bool
	// DefinitionPos is where the definition's declarator is (zero for a
	// declaration only).
	DefinitionPos Position
}

// Symbol is a file-scope declaration. A Symbol is a snapshot; its slices must
// not be modified.
type Symbol struct {
	Name string
	Kind SymbolKind
	// Type is the declared type: the function type, the object type, the type
	// a typedef names, the enum (or int) type of an enumerator, the record or
	// enum type of a tag.
	Type ctypes.Type
	// Pos is where the first declaration's name is.
	Pos     Position
	Storage StorageClass
	Linkage Linkage
	// ThreadLocal is thread_local on an object.
	ThreadLocal bool
	// Defined is a function with a body, an object with an initializer or a
	// tentative definition, a complete tag; typedefs and enumerators are
	// always defined.
	Defined bool
	// Attributes lists every attribute written on a declaration of the entity.
	Attributes []Attribute
	// Func is set for FunctionSymbol.
	Func *Function
	// HasInitializer is set for an object declared with an initializer.
	HasInitializer bool
	// Const is the value of an enumerator, and of an object whose initializer
	// the parser folded to a constant (integer, floating or string).
	Const *ConstValue
	// TypedefOf names the typedef this typedef was written in terms of
	// ("typedef size_t T;" has TypedefOf "size_t"), when it was one.
	TypedefOf string
	// Enum is the enum type of an enumerator.
	Enum ctypes.Type
}

// Unit is the result of Parse. All its methods are safe for concurrent use.
type Unit struct {
	// Name is the name of the main source.
	Name string
	// Target is the target it was parsed for.
	Target ctypes.Target
	// Diagnostics are the errors and warnings in the order they were
	// produced; an error, if any, is last.
	Diagnostics []Diagnostic
	// DroppedDiagnostics counts diagnostics beyond Limits.MaxDiagnostics.
	DroppedDiagnostics int
	// Complete is false when the parse stopped at an error (the symbols are
	// those before it) or never started (a preprocessing error).
	Complete bool

	symbols  []Symbol
	ordinary map[string]int
	tags     map[string]int
	internal *frontend.IntTranslationUnit
	tokens   []frontend.PpToken
	files    interface{ Macros() []frontend.MacroInfo }

	once       sync.Once
	cachedToks []Token
	macros     []MacroDef
	name       func(string) string
}

// HasErrors reports an Error severity diagnostic.
func (u *Unit) HasErrors() bool {
	for _, d := range u.Diagnostics {
		if d.Severity == Error {
			return true
		}
	}
	return false
}

// Symbols lists every file-scope declaration in translation order (the order
// the declarations appear in the preprocessed unit, headers included).
func (u *Unit) Symbols() []Symbol { return append([]Symbol(nil), u.symbols...) }

// Lookup finds a function, object, typedef or enumerator by its name in the
// ordinary identifier namespace.
func (u *Unit) Lookup(name string) (Symbol, bool) {
	if i, ok := u.ordinary[name]; ok {
		return u.symbols[i], true
	}
	return Symbol{}, false
}

// LookupTag finds a struct, union or enum by its tag.
func (u *Unit) LookupTag(name string) (Symbol, bool) {
	if i, ok := u.tags[name]; ok {
		return u.symbols[i], true
	}
	return Symbol{}, false
}

// Filter iterates over the symbols of the kinds given (all when none).
func (u *Unit) Filter(kinds ...SymbolKind) iter.Seq[Symbol] {
	return func(yield func(Symbol) bool) {
		for _, s := range u.symbols {
			if len(kinds) > 0 {
				found := false
				for _, k := range kinds {
					found = found || s.Kind == k
				}
				if !found {
					continue
				}
			}
			if !yield(s) {
				return
			}
		}
	}
}

// Functions iterates over the function symbols.
func (u *Unit) Functions() iter.Seq[Symbol] { return u.Filter(FunctionSymbol) }

// Objects iterates over the file-scope variables.
func (u *Unit) Objects() iter.Seq[Symbol] { return u.Filter(ObjectSymbol) }

// Typedefs iterates over the typedef names.
func (u *Unit) Typedefs() iter.Seq[Symbol] { return u.Filter(TypedefSymbol) }

// Tokens returns the preprocessed tokens of the unit (without newlines), with
// their positions and macro expansion chains.
func (u *Unit) Tokens() []Token {
	u.load()
	return append([]Token(nil), u.cachedToks...)
}

// Macros returns the macro table at the end of the unit, sorted by name.
func (u *Unit) Macros() []MacroDef {
	u.load()
	return append([]MacroDef(nil), u.macros...)
}

func (u *Unit) load() {
	u.once.Do(func() {
		if u.name == nil {
			u.name = func(s string) string { return s }
		}
		u.cachedToks = convertTokens(u.tokens, u.name)
		if u.files != nil {
			u.macros = macroDefsFrom(u.files.Macros(), u.name)
		}
	})
}

// ConstKind says which field of a ConstValue is set.
type ConstKind uint8

const (
	ConstInt ConstKind = iota + 1
	ConstFloat
	ConstString
)

// ConstValue is a constant the parser folded.
type ConstValue struct {
	Kind ConstKind
	// Int is the value of an integer, character, bool or enum constant.
	Int *big.Int
	// Float is the exact value of a finite float, double or long double
	// constant; FloatBits is the precision of its type (24, 53, 64, 113).
	Float     *big.Float
	FloatBits int
	// String is the content of a char array initialized by a string literal,
	// up to the first null character.
	String string
}

// Int64 returns the integer value when it fits an int64.
func (c ConstValue) Int64() (int64, bool) {
	if c.Kind != ConstInt || c.Int == nil || !c.Int.IsInt64() {
		return 0, false
	}
	return c.Int.Int64(), true
}

// Uint64 returns the integer value when it fits a uint64.
func (c ConstValue) Uint64() (uint64, bool) {
	if c.Kind != ConstInt || c.Int == nil || !c.Int.IsUint64() {
		return 0, false
	}
	return c.Int.Uint64(), true
}

// Float64 returns the floating value rounded to a float64.
func (c ConstValue) Float64() (float64, bool) {
	if c.Kind != ConstFloat || c.Float == nil {
		return 0, false
	}
	f, _ := c.Float.Float64()
	return f, true
}

func convertConst(v frontend.ConstantValue) *ConstValue {
	switch v.Kind {
	case frontend.ConstantInt:
		return &ConstValue{Kind: ConstInt, Int: v.Int}
	case frontend.ConstantFloat:
		return &ConstValue{Kind: ConstFloat, Float: v.Float, FloatBits: v.Bits}
	case frontend.ConstantString:
		return &ConstValue{Kind: ConstString, String: v.String}
	}
	return nil
}

func (u *Unit) position(s *session, p frontend.SourcePosition) Position {
	if p.Line == 0 {
		return Position{}
	}
	return Position{File: s.publicName(p.Name), Line: p.Line, Col: p.Column()}
}

func convertAttrs(s *session, in []frontend.AttributeInfo) []Attribute {
	var out []Attribute
	for _, a := range in {
		out = append(out, Attribute{Prefix: a.Prefix, Name: a.Name, GNU: a.GNU, Args: a.Args,
			Pos: Position{File: s.publicName(a.Pos.Name), Line: a.Pos.Line, Col: a.Pos.Column()}})
	}
	return out
}

// build fills the symbols from the front end's unit.
func (u *Unit) build(s *session) {
	in := u.internal
	u.name = s.publicName
	if in == nil {
		return
	}
	u.Complete = in.Complete
	pos := func(p frontend.SourcePosition) Position { return u.position(s, p) }
	var syms []Symbol
	for _, d := range in.Declarations {
		if d.Pos.Line == 0 {
			continue // declared by the compiler itself
		}
		params := make([]frontend.IntParameter, len(d.Params))
		for i, t := range d.Params {
			params[i].Typ = t
			if i < len(d.ParamNames) {
				params[i].Name = d.ParamNames[i]
			}
		}
		typ := frontend.FunctionType(d.Result, params, d.Variadic)
		fn := &Function{Result: ctypes.FromInternal(d.Result), Variadic: d.Variadic, Noreturn: d.Noreturn, Inline: d.InlineSpecified()}
		for _, p := range params {
			fn.Params = append(fn.Params, ctypes.Param{Name: p.Name, Type: ctypes.FromInternal(p.Typ)})
		}
		sym := Symbol{Name: d.Name, Kind: FunctionSymbol, Type: ctypes.FromInternal(typ), Pos: pos(d.Pos), Linkage: ExternalLinkage,
			Defined: d.Definition != nil, Attributes: convertAttrs(s, in.FunctionAttributes(d)), Func: fn}
		if d.Internal {
			sym.Storage, sym.Linkage = StorageStatic, InternalLinkage
		} else if d.Definition == nil {
			sym.Storage = StorageExtern
		}
		if d.Definition != nil {
			fn.DefinitionPos = pos(d.Definition.Pos)
		}
		syms = append(syms, sym)
	}
	for _, o := range in.Objects {
		if o.Pos.Line == 0 || !isIdentifier(o.Name) {
			continue
		}
		sym := Symbol{Name: o.Name, Kind: ObjectSymbol, Type: ctypes.FromInternal(o.Typ), Pos: pos(o.Pos), Linkage: ExternalLinkage,
			ThreadLocal: o.ThreadLocal, Defined: o.IsDefinition(), HasInitializer: o.HasInitializer(),
			Attributes: convertAttrs(s, in.ObjectAttributes(o))}
		if o.Internal {
			sym.Storage, sym.Linkage = StorageStatic, InternalLinkage
		} else if !sym.Defined {
			sym.Storage = StorageExtern
		}
		if v, ok := o.ConstantValue(); ok {
			sym.Const = convertConst(v)
		}
		syms = append(syms, sym)
	}
	for name, typ := range in.FileTypedefs {
		if !isIdentifier(name) {
			continue
		}
		pos, ok := in.TypedefPos[name]
		if !ok {
			continue // made by the compiler
		}
		syms = append(syms, Symbol{Name: name, Kind: TypedefSymbol, Type: ctypes.FromInternal(typ), Pos: u.position(s, pos), Defined: true,
			Attributes: convertAttrs(s, in.TypedefAttributes(name)), TypedefOf: in.TypedefOf[name]})
	}
	for name, rec := range in.FileTags {
		var typ frontend.CType
		var defined bool
		var tpos frontend.SourcePosition
		switch {
		case rec.Enum != nil:
			typ, defined, tpos = frontend.EnumType(rec.Enum), rec.Enum.Complete(), rec.Enum.Pos()
		default:
			typ, defined, tpos = frontend.RecordType(rec), rec.Complete, rec.Pos
		}
		syms = append(syms, Symbol{Name: name, Kind: TagSymbol, Type: ctypes.FromInternal(typ), Pos: u.position(s, tpos), Defined: defined,
			Attributes: convertAttrs(s, in.TagAttributes(typ))})
	}
	for _, e := range in.Enumerators {
		sym := Symbol{Name: e.Name, Kind: EnumeratorSymbol, Type: ctypes.FromInternal(e.Type()), Pos: u.position(s, e.Pos), Defined: true,
			Const: &ConstValue{Kind: ConstInt, Int: e.Value()}, Attributes: convertAttrs(s, in.EnumeratorAttributes(e))}
		if e.Enum != nil {
			sym.Enum = ctypes.FromInternal(frontend.EnumType(e.Enum))
		}
		syms = append(syms, sym)
	}
	// Translation order: by the first appearance of the file in the token
	// stream, then line and column; ties by kind and name.
	fileOrder := map[string]int{}
	for _, t := range u.tokens {
		if _, ok := fileOrder[s.publicName(t.Pos.Name)]; !ok {
			fileOrder[s.publicName(t.Pos.Name)] = len(fileOrder)
		}
	}
	rank := fileOrder
	sort.SliceStable(syms, func(i, j int) bool {
		a, b := syms[i], syms[j]
		ra, oka := rank[a.Pos.File]
		rb, okb := rank[b.Pos.File]
		if !oka {
			ra = len(rank) + 1
		}
		if !okb {
			rb = len(rank) + 1
		}
		switch {
		case ra != rb:
			return ra < rb
		case a.Pos.Line != b.Pos.Line:
			return a.Pos.Line < b.Pos.Line
		case a.Pos.Col != b.Pos.Col:
			return a.Pos.Col < b.Pos.Col
		case a.Kind != b.Kind:
			return a.Kind < b.Kind
		}
		return a.Name < b.Name
	})
	u.symbols = syms
}

func isIdentifier(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || i > 0 && c >= '0' && c <= '9' || c >= 0x80) {
			return false
		}
	}
	return true
}

// finish indexes the symbols and stores what the lazy views need.
func (u *Unit) finish(s *session) {
	u.ordinary, u.tags = map[string]int{}, map[string]int{}
	for i, sym := range u.symbols {
		if sym.Kind == TagSymbol {
			u.tags[sym.Name] = i
		} else {
			u.ordinary[sym.Name] = i
		}
	}
	u.name = s.publicName
}
