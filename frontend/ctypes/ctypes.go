// Package ctypes is the read-only view of C types that the nyancc front end
// produces: kinds, sizes and alignments for a target, qualifiers, pointees,
// array lengths, function signatures, record members with offsets and
// bit-field positions, enumerators and the C spelling of a type.
//
// The values are snapshots: a Type never changes and can be shared between
// goroutines. Layout queries (Size, Align, Offset and the bit-field
// placement) follow the ABI of the Target the unit was parsed for, which is
// what gcc does on that target; the front end checks them against gcc with a
// random differential test. This is v0 of the API and has no compatibility
// promise.
package ctypes

import (
	"fmt"
	"math/big"
	"runtime"
	"strings"

	"github.com/nyanjit/nyancc/internal/frontend"
)

// Kind classifies a type.
type Kind uint8

const (
	Invalid Kind = iota // the zero Type
	Void
	Bool
	Char // plain char
	SChar
	UChar
	Short
	UShort
	Int
	UInt
	Long
	ULong
	LongLong
	ULongLong
	BitInt // _BitInt(N) and unsigned _BitInt(N); see Type.Bits
	Float
	Double
	LongDouble
	Complex // _Complex float, double or long double; Elem is the component
	Pointer
	Array
	Function
	Struct
	Union
	Enum
	Nullptr // nullptr_t
)

var kindNames = [...]string{"invalid", "void", "bool", "char", "signed char", "unsigned char", "short", "unsigned short", "int", "unsigned int",
	"long", "unsigned long", "long long", "unsigned long long", "_BitInt", "float", "double", "long double", "_Complex", "pointer", "array",
	"function", "struct", "union", "enum", "nullptr_t"}

func (k Kind) String() string {
	if int(k) < len(kindNames) {
		return kindNames[k]
	}
	return fmt.Sprintf("Kind(%d)", int(k))
}

// IsInteger reports the integer kinds, including Bool, Char, BitInt and Enum.
func (k Kind) IsInteger() bool { return k >= Bool && k <= BitInt || k == Enum }

// IsFloating reports Float, Double and LongDouble.
func (k Kind) IsFloating() bool { return k >= Float && k <= LongDouble }

// IsRecord reports Struct and Union.
func (k Kind) IsRecord() bool { return k == Struct || k == Union }

// Qualifiers are the type qualifiers of a Type.
type Qualifiers uint8

const (
	Const Qualifiers = 1 << iota
	Restrict
	Volatile
	Atomic
)

func (q Qualifiers) String() string {
	var parts []string
	for _, f := range []struct {
		q Qualifiers
		s string
	}{{Const, "const"}, {Volatile, "volatile"}, {Restrict, "restrict"}, {Atomic, "_Atomic"}} {
		if q&f.q != 0 {
			parts = append(parts, f.s)
		}
	}
	return strings.Join(parts, " ")
}

// Type is a C type. The zero Type has Kind Invalid.
type Type struct{ t frontend.CType }

// FromInternal wraps a front-end type. It is for the packages of this module
// that build on the front end (cparse); other code gets Types from a Unit.
func FromInternal(t frontend.CType) Type { return Type{t} }

// Internal returns the front-end type behind a Type.
func (t Type) Internal() frontend.CType { return t.t }

// IsValid reports that the Type is not the zero value.
func (t Type) IsValid() bool { return t.t.Name != "" || t.t.Kind != 0 || t.t.Width != 0 }

// Kind returns the kind of the type. An enum type has Kind Enum, a typedef
// name has the kind of the type it names.
func (t Type) Kind() Kind {
	c := t.t
	if !t.IsValid() {
		return Invalid
	}
	if c.Enum != nil {
		return Enum
	}
	switch c.Kind {
	case frontend.CPointer:
		return Pointer
	case frontend.CArray:
		return Array
	case frontend.CRecordObject:
		if c.Record != nil && c.Record.Union {
			return Union
		}
		return Struct
	case frontend.CFloating:
		switch {
		case c.Width == 32:
			return Float
		case c.Width == 64:
			return Double
		}
		return LongDouble
	case frontend.CNullptr:
		return Nullptr
	case frontend.CInteger:
		if c.BitPrecise {
			return BitInt
		}
		switch c.Name {
		case "bool":
			return Bool
		case "char":
			return Char
		case "signed char":
			return SChar
		case "unsigned char":
			return UChar
		case "short":
			return Short
		case "unsigned short":
			return UShort
		case "int":
			return Int
		case "unsigned int":
			return UInt
		case "long":
			return Long
		case "unsigned long":
			return ULong
		case "long long":
			return LongLong
		case "unsigned long long":
			return ULongLong
		}
		return Invalid
	}
	if c.IsVoid() {
		return Void
	}
	if c.IsFunction() {
		return Function
	}
	if c.IsComplex() {
		return Complex
	}
	return Invalid
}

// Size is sizeof the type in bytes; 0 for void, functions, incomplete types
// and variable length arrays (see Complete and IsVLA).
func (t Type) Size() int64 {
	if !t.IsValid() || t.t.IsFunction() || t.t.IsVoid() {
		return 0
	}
	return int64(t.t.Size())
}

// Align is _Alignof the type in bytes (0 when it has none).
func (t Type) Align() int64 {
	if !t.IsValid() || t.t.IsFunction() || t.t.IsVoid() || !t.Complete() {
		return 0
	}
	return int64(t.t.Align())
}

// Complete reports a complete object type (not void, a function, an
// incomplete array or an incomplete record or enum).
func (t Type) Complete() bool {
	if !t.IsValid() {
		return false
	}
	if t.t.IsRecord() {
		return t.t.Record != nil && t.t.Record.Complete
	}
	if t.t.IsArray() && t.t.Bound != nil {
		return true
	}
	return t.t.IsCompleteObject()
}

// Qualifiers returns the qualifiers of the type. For an array they are those
// of the element type, as C defines them.
func (t Type) Qualifiers() Qualifiers {
	var q Qualifiers
	c := t.t.Qualifiers()
	if c&frontend.CConst != 0 {
		q |= Const
	}
	if c&frontend.CVolatile != 0 {
		q |= Volatile
	}
	if c&frontend.CAtomic != 0 || t.t.IsAtomic() {
		q |= Atomic
	}
	if c&frontend.CRestrict != 0 {
		q |= Restrict
	}
	return q
}

// Unqualified returns the type without its qualifiers (arrays keep the
// qualifiers of their elements, which are part of the element type).
func (t Type) Unqualified() Type { return Type{t.t.Unqualified()} }

// Signed reports a signed integer type (plain char follows the target).
func (t Type) Signed() bool {
	c := t.t
	if c.Enum != nil {
		c = c.Enum.Base
	}
	return c.Kind == frontend.CInteger && !c.Unsigned && c.Width != 0
}

// Bits is the value width in bits of an integer, floating or BitInt type:
// 32 for int, 1 for bool is reported as 8 (its storage), N for _BitInt(N).
func (t Type) Bits() int {
	if !t.IsValid() {
		return 0
	}
	switch {
	case t.t.IsComplex():
		return t.t.Width / 2
	case t.t.IsLongDouble():
		return t.t.Size() * 8
	}
	if t.t.Enum != nil {
		return t.t.Enum.Base.Width
	}
	return t.t.Width
}

// Elem is the pointee of a pointer, the element type of an array and the
// component of a complex type; the zero Type for the others.
func (t Type) Elem() Type {
	switch {
	case t.t.IsComplex():
		return Type{t.t.ComplexComponent()}
	case (t.t.IsPointer() || t.t.IsArray()) && t.t.Elem != nil:
		return Type{*t.t.Elem}
	}
	return Type{}
}

// Len is the number of elements of an array with a constant length; ok is
// false for a variable length array and for an array of unknown length.
func (t Type) Len() (n int64, ok bool) {
	if !t.t.IsArray() || t.t.Bound != nil || t.t.IsIncompleteArray() {
		return 0, false
	}
	return int64(t.t.Count), true
}

// IsVLA reports a variable length array.
func (t Type) IsVLA() bool { return t.t.IsVLA() }

// IsIncompleteArray reports an array of unknown (or zero) length.
func (t Type) IsIncompleteArray() bool { return t.t.IsIncompleteArray() }

// Param is a function parameter.
type Param struct {
	Name string // "" when the declaration does not name it
	Type Type   // after adjustment: arrays and functions are pointers
}

// Result is the return type of a function type.
func (t Type) Result() Type {
	if !t.t.IsFunction() {
		return Type{}
	}
	return Type{t.t.Function.Result}
}

// Params are the parameters of a function type (nil for a prototype with
// (void) or no parameters).
func (t Type) Params() []Param {
	if !t.t.IsFunction() {
		return nil
	}
	var out []Param
	for _, p := range t.t.Function.Params {
		out = append(out, Param{Name: p.Name, Type: Type{p.Typ}})
	}
	return out
}

// Variadic reports a function type that ends in an ellipsis.
func (t Type) Variadic() bool { return t.t.IsFunction() && t.t.Function.Variadic }

// Tag is the tag of a struct, union or enum ("" when anonymous).
func (t Type) Tag() string {
	switch {
	case t.t.Enum != nil:
		return t.t.Enum.Tag()
	case t.t.IsRecord() && t.t.Record != nil:
		return t.t.Record.Tag
	}
	return ""
}

// Member is a member of a struct or union.
type Member struct {
	Name string // "" for an anonymous struct or union member and an unnamed bit-field
	Type Type
	// Offset is the byte offset of the member (of the byte holding the first
	// bit of a bit-field).
	Offset int64
	// BitOffset is the offset of the first bit from the start of the record:
	// Offset*8 plus the shift within that byte for a bit-field.
	BitOffset int64
	// BitWidth is the width of a bit-field in bits (0 for a zero-width one and
	// for members that are not bit-fields; see IsBitField).
	BitWidth   int
	IsBitField bool
	// Align is the alignment the member's type (or _Alignas) gives it.
	Align int64
	// Anonymous is an unnamed struct or union member whose members are
	// accessible as members of the enclosing record.
	Anonymous bool
	// Flexible is a flexible array member.
	Flexible bool
}

// Members lists the members of a complete struct or union in declaration
// order (nil for other types and for incomplete records).
func (t Type) Members() []Member {
	if !t.t.IsRecord() || t.t.Record == nil || !t.t.Record.Complete {
		return nil
	}
	out := make([]Member, 0, len(t.t.Record.Fields))
	for _, f := range t.t.Record.Fields {
		m := Member{Name: f.Name, Type: Type{f.Typ}, Offset: int64(f.Offset), BitOffset: int64(f.Offset)*8 + int64(f.Shift),
			IsBitField: f.BitField, Anonymous: f.Anonymous, Flexible: f.Flexible}
		if f.BitField {
			m.BitWidth = f.Bits
			m.Align = int64(f.Typ.Align())
		} else {
			m.Align = int64(f.Typ.Align())
		}
		if f.HasAlignment && int64(f.Alignment) > m.Align {
			m.Align = int64(f.Alignment)
		}
		out = append(out, m)
	}
	return out
}

// HasFlexibleArray reports a record with a flexible array member (also one
// reached through a last member, a GNU extension).
func (t Type) HasFlexibleArray() bool { return t.t.ContainsFlexibleArray() }

// Pack is the #pragma pack limit in effect where the record was defined
// (0 for none).
func (t Type) Pack() int {
	if t.t.IsRecord() && t.t.Record != nil {
		return t.t.Record.Pack
	}
	return 0
}

// EnumConstant is an enumeration constant of an enum type.
type EnumConstant struct {
	Name  string
	Value *big.Int
}

// Underlying is the underlying integer type of an enum type.
func (t Type) Underlying() Type {
	if t.t.Enum == nil {
		return Type{}
	}
	return Type{t.t.Enum.Base}
}

// Constants lists the enumeration constants of an enum type in declaration
// order (nil when it has none or is incomplete).
func (t Type) Constants() []EnumConstant {
	if t.t.Enum == nil {
		return nil
	}
	var out []EnumConstant
	for _, c := range t.t.Enum.Constants() {
		out = append(out, EnumConstant{Name: c.Name, Value: c.Value})
	}
	return out
}

// Compatible reports whether two types are compatible in the sense of
// 6.2.7 (the same type, ignoring top-level qualifiers).
func Compatible(a, b Type) bool {
	return frontend.CompatibleCType(a.t.Unqualified(), b.t.Unqualified())
}

// String is the C spelling of the type: "unsigned long", "const char *",
// "int [4]", "void (*)(int, ...)", "struct S", "enum E". An anonymous record
// or enum is spelled "struct <anonymous>" and "enum <anonymous>".
func (t Type) String() string { return t.Declare("") }

// Declare spells a declaration of name with this type: t.Declare("x") for
// "void (*)(int)" gives "void (*x)(int)". An empty name gives the type name.
func (t Type) Declare(name string) string {
	if !t.IsValid() {
		return "<invalid>"
	}
	return strings.TrimSpace(spell(t.t, name, 0))
}

func qualString(c frontend.CQualifier, atomic bool) string {
	var parts []string
	if c&frontend.CConst != 0 {
		parts = append(parts, "const")
	}
	if c&frontend.CVolatile != 0 {
		parts = append(parts, "volatile")
	}
	if c&frontend.CRestrict != 0 {
		parts = append(parts, "restrict")
	}
	if atomic {
		parts = append(parts, "_Atomic")
	}
	return strings.Join(parts, " ")
}

// spell writes the declaration of inner with type c by the usual inside-out
// rule. depth bounds the recursion on malformed or cyclic input.
func spell(c frontend.CType, inner string, depth int) string {
	if depth > 200 {
		return "... " + inner
	}
	t := Type{c}
	switch t.Kind() {
	case Pointer:
		q := qualString(c.Qual&^frontend.CAtomic, c.Qual&frontend.CAtomic != 0)
		star := "*" + q
		if q != "" && inner != "" {
			star += " "
		}
		star += inner
		elem := *c.Elem
		if k := (Type{elem}).Kind(); k == Array || k == Function {
			star = "(" + star + ")"
		}
		return spell(elem, star, depth+1)
	case Array:
		suffix := "[]"
		if n, ok := t.Len(); ok {
			suffix = fmt.Sprintf("[%d]", n)
		} else if t.IsVLA() {
			suffix = "[*]"
		}
		return spell(*c.Elem, inner+suffix, depth+1)
	case Function:
		var params []string
		for _, p := range c.Function.Params {
			params = append(params, spell(p.Typ, "", depth+1))
		}
		if c.Function.Variadic {
			params = append(params, "...")
		}
		if len(params) == 0 {
			params = []string{"void"}
		}
		return spell(c.Function.Result, inner+"("+strings.Join(params, ", ")+")", depth+1)
	}
	base := baseName(t)
	if q := qualString(c.Qual&^frontend.CAtomic, c.Qual&frontend.CAtomic != 0); q != "" {
		base = q + " " + base
	}
	if inner == "" {
		return base
	}
	return base + " " + inner
}

func baseName(t Type) string {
	c := t.t
	switch t.Kind() {
	case Struct, Union:
		if tag := t.Tag(); tag != "" {
			return t.Kind().String() + " " + tag
		}
		return t.Kind().String() + " <anonymous>"
	case Enum:
		if tag := t.Tag(); tag != "" {
			return "enum " + tag
		}
		return "enum <anonymous>"
	case BitInt:
		return c.Name
	case Complex:
		return t.Elem().String() + " _Complex"
	case Bool:
		return "bool"
	case Invalid:
		return c.Name
	}
	return t.Kind().String()
}

// Scalar names a scalar type whose size and alignment a Target states.
type Scalar uint8

const (
	ScalarBool Scalar = iota
	ScalarChar
	ScalarShort
	ScalarInt
	ScalarLong
	ScalarLongLong
	ScalarPointer
	ScalarFloat
	ScalarDouble
	ScalarLongDouble
	ScalarInt128
)

// LongDoubleFormat is the representation of long double.
type LongDoubleFormat uint8

const (
	LongDoubleNone      LongDoubleFormat = iota // no long double on the target
	LongDoubleX87                               // 80-bit extended precision
	LongDoubleBinary128                         // IEEE binary128
)

// Target is the machine a unit is parsed for: its data model, the sizes and
// alignments of the scalar types, the signedness of char and wchar_t, the
// long double format and the like. The six Linux targets of the compiler
// (amd64, arm64, riscv64, loong64, ppc64le) and 386 (layout and parsing only)
// are available through TargetFor. The zero Target is invalid; use Host.
type Target struct {
	t  frontend.Target
	ok bool
}

// TargetFor returns the Target for a GOARCH name: "amd64", "arm64", "386",
// "riscv64", "loong64" or "ppc64le".
func TargetFor(arch string) (Target, error) {
	switch arch {
	case "amd64", "arm64", "386", "riscv64", "loong64", "ppc64le":
		return Target{frontend.TargetFor(arch), true}, nil
	}
	return Target{}, fmt.Errorf("ctypes: unsupported target architecture %q", arch)
}

// Host returns the Target of the running process, or amd64 when the process
// runs on an architecture the compiler does not know.
func Host() Target {
	if t, err := TargetFor(runtime.GOARCH); err == nil {
		return t
	}
	t, _ := TargetFor("amd64")
	return t
}

// Targets lists the architecture names TargetFor accepts, in a fixed order.
func Targets() []string {
	return []string{"386", "amd64", "arm64", "loong64", "ppc64le", "riscv64"}
}

// Internal returns the front-end target (for the packages of this module).
func (t Target) Internal() frontend.Target {
	if !t.ok {
		return Host().t
	}
	return t.t
}

// IsValid reports that the Target was made by TargetFor or Host.
func (t Target) IsValid() bool { return t.ok }

// WithGoABILimits returns the Target with the arity limits of a go_abi entry
// and of an outbound Go call set. They are facts of the code generator, not of
// the C ABI: the front end only checks go_abi functions against them (zero
// keeps the smallest limits of any target).
func (t Target) WithGoABILimits(entry, call int) Target {
	t = Target{t.Internal(), true}
	t.t.GoEntryArguments, t.t.GoCallArguments = entry, call
	return t
}

// CharSigning selects the signedness of plain char: CharDefault is the
// psABI default of the architecture (unsigned on arm64, riscv64 and ppc64le,
// signed on amd64, 386 and loong64), CharSigned is -fsigned-char and
// CharUnsigned is -funsigned-char.
type CharSigning = frontend.CharSigning

const (
	CharDefault  = frontend.CharDefault
	CharSigned   = frontend.CharSigned
	CharUnsigned = frontend.CharUnsigned
)

// WithPlainChar returns the Target with the signedness of plain char
// overridden (CharDefault keeps the architecture's). The override is part of
// the value: sessions for Targets with different overrides are independent.
// PlainCharSigned, the predefined macros (__CHAR_UNSIGNED__, CHAR_MIN),
// character constants and the type of char objects follow it.
func (t Target) WithPlainChar(c CharSigning) Target {
	return Target{t.Internal().WithPlainChar(c), true}
}

// Arch is the GOARCH name.
func (t Target) Arch() string { return t.Internal().Arch }

// Sizeof and Alignof are the size and alignment, in bytes, of a scalar type
// (0 when the target has none, such as long double on riscv64 here).
func (t Target) Sizeof(s Scalar) int  { return t.Internal().Sizeof(frontend.ScalarKind(s)) }
func (t Target) Alignof(s Scalar) int { return t.Internal().Alignof(frontend.ScalarKind(s)) }

// PointerSize is sizeof(void *).
func (t Target) PointerSize() int { return t.Sizeof(ScalarPointer) }

// PlainCharSigned reports that plain char is signed: the architecture's
// default unless WithPlainChar overrode it.
func (t Target) PlainCharSigned() bool { return !t.Internal().PlainCharUnsigned }

// WCharSigned reports that wchar_t is signed.
func (t Target) WCharSigned() bool { return !t.Internal().WCharUnsigned }

// LongDouble is the format of long double.
func (t Target) LongDouble() LongDoubleFormat { return LongDoubleFormat(t.Internal().LongDouble) }

// BigEndian reports a big-endian target (none of the supported ones).
func (t Target) BigEndian() bool { return t.Internal().Endian == frontend.BigEndian }

// MaxAlign is _Alignof(max_align_t).
func (t Target) MaxAlign() int { return t.Internal().MaxAlign }

// HasInt128 reports that __int128 exists (as a layout-only type).
func (t Target) HasInt128() bool { return t.Internal().Int128 }

// AtomicLockFree is the largest size in bytes of an integer that atomic
// operations handle without the runtime library.
func (t Target) AtomicLockFree() int { return t.Internal().AtomicLockFree }
