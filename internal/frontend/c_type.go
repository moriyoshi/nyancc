package frontend

import (
	"fmt"
	"math"
)

type CQualifier uint8

const (
	CConst CQualifier = 1 << iota
	CRestrict
	CVolatile
	CAtomic
)

type CTypeKind uint8

const (
	CInteger CTypeKind = iota
	CPointer
	CArray
	CRecordObject
	CFloating
	cComplex
	cVoid
	cFunction
	CNullptr
)

// CType describes C types. The package-level integer types are the LP64 model; a
// Target builds the types of its own model from them (Target.Integer and the
// like). Width is the
// logical value width for scalars. Aggregates use size and alignment for
// storage, independently of any machine value width.
type CType struct {
	Qual           CQualifier
	Name           string
	Width          int
	Rank           int
	Unsigned       bool
	BitPrecise     bool
	Kind           CTypeKind
	Elem           *CType
	Count          int
	Bound          *CArrayBound
	arrayParamQual CQualifier
	Record         *CRecord
	Enum           *CEnum
	Function       *CFunctionType
	LongDouble     LongDoubleFormat
	// Store is the size in bytes of a floating or complex type whose object
	// is larger or smaller than Width/8 (long double on 386: 12); zero means
	// Width/8.
	Store int
	// MaxAlign caps the alignment in bytes of a scalar whose alignment is
	// below its size (long long and double on 386: 4); zero means natural.
	MaxAlign int
}

// qualifyCType adds qualifiers to a type. Array qualification is represented
// on the element, so multidimensional arrays inherit it at every level.
func qualifyCType(t CType, q CQualifier) (CType, error) {
	if q&CAtomic != 0 {
		if t.IsArray() || t.IsFunction() || t.IsVoid() {
			return CType{}, fmt.Errorf("unsupported atomic type %s", t.Name)
		}
	}
	if t.IsArray() {
		elem, err := qualifyCType(*t.Elem, q)
		if err != nil {
			return CType{}, err
		}
		t.Elem = &elem
		return t, nil
	}
	if q&CRestrict != 0 && (!t.IsPointer() || t.Elem.IsFunction()) {
		return CType{}, fmt.Errorf("restrict requires a pointer to an object type")
	}
	t.Qual |= q
	return t, nil
}

func (t CType) Qualifiers() CQualifier {
	if t.IsArray() {
		return t.Qual | (t.Elem.Qualifiers() &^ CAtomic)
	}
	return t.Qual
}

// Unqualified removes qualifiers and atomicity at the outermost level.
// Array qualification follows the element type, except for _Atomic.
func (t CType) Unqualified() CType {
	t.Qual = 0
	if t.IsArray() {
		elem := t.Elem.Unqualified()
		elem.Qual |= t.Elem.Qual & CAtomic
		t.Elem = &elem
	}
	return t
}

func (t CType) isModifiable() bool {
	if t.Qualifiers()&CConst != 0 || t.IsArray() || t.IsVoid() || t.IsFunction() || t.Size() == 0 {
		return false
	}
	return !t.containsConstMember()
}

// Check array and record members recursively, but never follow pointers.
func (t CType) containsConstMember() bool {
	if t.Qualifiers()&CConst != 0 {
		return true
	}
	if t.IsArray() {
		return t.Elem.containsConstMember()
	}
	if t.IsRecord() {
		for _, field := range t.Record.Fields {
			if field.Typ.containsConstMember() {
				return true
			}
		}
	}
	return false
}

// maxTypeNameLength bounds the diagnostic spelling of a derived type. Without a
// bound, a declarator with n derivations builds names of total length O(n^2).
const maxTypeNameLength = 256

func derivedName(prefix, inner, suffix string) string {
	if len(inner) >= maxTypeNameLength {
		return inner
	}
	return prefix + inner + suffix
}

func PointerTo(elem CType) CType {
	return CType{Name: derivedName("", elem.Name, " *"), Width: 64, Unsigned: true, Kind: CPointer, Elem: &elem}
}

func ArrayOf(elem CType, count int) (CType, error) {
	size := elem.Size()
	switch {
	case !elem.isCompleteObject():
		return CType{}, fmt.Errorf("array element type %s is incomplete", elem.Name)
	case elem.ContainsFlexibleArray():
		return CType{}, fmt.Errorf("array element type %s contains a flexible array member", elem.Name)
	case count < 0 || (size != 0 && count > math.MaxInt/size):
		return CType{}, fmt.Errorf("invalid array bound %d for %s", count, elem.Name)
	}
	return CType{Name: derivedName(fmt.Sprintf("array of %d ", count), elem.Name, ""), Kind: CArray, Elem: &elem, Count: count}, nil
}

func (t CType) IsVoid() bool     { return t.Kind == cVoid }
func (t CType) IsFunction() bool { return t.Kind == cFunction }
func (t CType) IsBool() bool {
	return (t.Enum != nil && t.Enum.Base.IsBool()) || t.Unqualified() == TargetBool
}
func (t CType) IsInteger() bool         { return t.Kind == CInteger && t.Width != 0 }
func (t CType) IsFloating() bool        { return t.Kind == CFloating }
func (t CType) IsComplex() bool         { return t.Kind == cComplex }
func (t CType) IsArithmetic() bool      { return t.IsInteger() || t.IsFloating() || t.IsComplex() }
func (t CType) IsScalar() bool          { return t.IsArithmetic() || t.IsPointer() || t.IsNullptr() }
func (t CType) IsPointer() bool         { return t.Kind == CPointer }
func (t CType) IsAtomic() bool          { return t.Qual&CAtomic != 0 }
func (t CType) IsNullptr() bool         { return t.Kind == CNullptr }
func (t CType) IsArray() bool           { return t.Kind == CArray }
func (t CType) isIncompleteArray() bool { return t.IsArray() && t.Count == 0 && t.Bound == nil }
func (t CType) IsVLA() bool {
	return t.IsArray() && !t.isIncompleteArray() && (t.Bound != nil || t.Elem.IsVLA())
}
func (t CType) isVariablyModified() bool {
	if t.IsFunction() {
		return t.Function.Result.isVariablyModified()
	}
	return (t.IsArray() && (t.Bound != nil || t.Elem.isVariablyModified())) || (t.IsPointer() && t.Elem.isVariablyModified())
}
func (t CType) isCompleteObject() bool {
	if t.IsVoid() || t.IsFunction() || t.isIncompleteArray() {
		return false
	}
	if t.IsArray() {
		return t.Elem.isCompleteObject()
	}
	return t.Size() != 0
}
func (t CType) RuntimeBounds() []*CArrayBound {
	var bounds []*CArrayBound
	for {
		switch {
		case t.IsArray(), t.IsPointer():
			if t.IsArray() && t.Bound != nil {
				bounds = append(bounds, t.Bound)
			}
			t = *t.Elem
		case t.IsFunction():
			t = t.Function.Result
		default:
			return bounds
		}
	}
}
func (t CType) IsRecord() bool          { return t.Kind == CRecordObject }
func (t CType) IsAggregate() bool       { return t.IsArray() || t.IsRecord() }
func (t CType) IsLongDouble() bool      { return t.IsFloating() && t.Width == 128 }
func (t CType) IsMemoryValue() bool     { return t.IsRecord() || t.IsLongDouble() || t.IsComplex() }
func (t CType) AtomicUsesRuntime() bool { return t.IsAtomic() && t.IsMemoryValue() }

// Complex values have the representation and alignment of a two-element
// array of their corresponding real type.
func ComplexType(component CType) CType {
	component = component.Unqualified()
	return CType{Name: derivedName("", component.Name, " _Complex"), Kind: cComplex, Width: component.Width * 2, LongDouble: component.LongDouble, Store: component.Store * 2, MaxAlign: component.MaxAlign}
}

func (t CType) ComplexComponent() CType {
	switch t.Width {
	case 64:
		return TargetFloat
	case 128:
		double := TargetDouble
		double.MaxAlign = t.MaxAlign
		return double
	case 256:
		return CType{Name: "long double", Kind: CFloating, Width: 128, LongDouble: t.LongDouble, Store: t.Store / 2, MaxAlign: t.MaxAlign}
	default:
		panic("invalid complex type")
	}
}

func LongDoubleType(target Target) CType {
	return target.withLayout(CType{Name: "long double", Kind: CFloating, Width: 128, LongDouble: target.LongDouble}, ScalarLongDouble)
}

const BitIntMaxWidth = 64

func bitIntType(width int, unsigned bool) CType {
	name := fmt.Sprintf("_BitInt(%d)", width)
	if unsigned {
		name = "unsigned " + name
	}
	return CType{Name: name, Width: width, Unsigned: unsigned, BitPrecise: true}
}

func (t CType) MachineBits() int {
	if !t.BitPrecise {
		return t.Width
	}
	switch {
	case t.Width <= 8:
		return 8
	case t.Width <= 16:
		return 16
	case t.Width <= 32:
		return 32
	default:
		return 64
	}
}

func (t CType) Size() int {
	switch t.Kind {
	case CArray:
		if t.Bound != nil {
			return 0
		}
		return t.Elem.Size() * t.Count
	case CRecordObject:
		return t.Record.Bytes
	default:
		if t.Store != 0 {
			return t.Store
		}
		return t.MachineBits() / 8
	}
}

func (t CType) Align() int {
	if t.IsAtomic() {
		size := t.Size()
		if size == 1 || size == 2 || size == 4 || size == 8 || size == 16 {
			return max(size, t.Unqualified().Align())
		}
	}
	switch t.Kind {
	case cComplex:
		return t.ComplexComponent().Align()
	case CArray:
		return t.Elem.Align()
	case CRecordObject:
		return t.Record.Alignment
	default:
		if t.MaxAlign != 0 {
			return min(t.Size(), t.MaxAlign)
		}
		return t.Size()
	}
}

func CompatibleCType(a, b CType) bool {
	return compatibleType(a, b, false, nil)
}

func CompatibleExternalCType(a, b CType) bool {
	return compatibleType(a, b, true, nil)
}

// sameCType preserves tag identity and array bounds for redeclarations that
// require the same type under 6.7.1 and 6.7.3.4.
func sameCType(a, b CType) bool {
	if a.Kind != b.Kind || a.Qualifiers() != b.Qualifiers() {
		return false
	}
	if a.Enum != nil || b.Enum != nil {
		return a.Enum == b.Enum
	}
	switch a.Kind {
	case CPointer:
		return sameCType(*a.Elem, *b.Elem)
	case CArray:
		return a.Count == b.Count && (a.Bound == nil) == (b.Bound == nil) && sameCType(*a.Elem, *b.Elem)
	case CRecordObject:
		return a.Record == b.Record
	case cFunction:
		left, right := a.Function, b.Function
		if left.Variadic != right.Variadic || len(left.Params) != len(right.Params) || !sameCType(left.Result, right.Result) {
			return false
		}
		for i, param := range left.Params {
			if !sameCType(param.Typ.Unqualified(), right.Params[i].Typ.Unqualified()) {
				return false
			}
		}
		return true
	default:
		return a.Unqualified() == b.Unqualified()
	}
}

func compatibleType(a, b CType, external bool, seen map[[2]*CRecord]bool) bool {
	if a.Enum != nil && b.Enum != nil {
		if a.Qualifiers() != b.Qualifiers() {
			return false
		}
		if a.Enum == b.Enum {
			return true
		}
		return compatibleEnum(a.Enum, b.Enum, external)
	}
	if a.Enum != nil {
		a = a.Enum.baseWithQual(a.Qual)
	}
	if b.Enum != nil {
		b = b.Enum.baseWithQual(b.Qual)
	}
	if a.Kind != b.Kind || a.Qualifiers() != b.Qualifiers() {
		return false
	}
	switch a.Kind {
	case CPointer:
		return compatibleType(*a.Elem, *b.Elem, external, seen)
	case CArray:
		return (a.Count == b.Count || a.Count == 0 || b.Count == 0) && compatibleType(*a.Elem, *b.Elem, external, seen)
	case CRecordObject:
		return compatibleRecord(a.Record, b.Record, external, seen)
	case cFunction:
		left, right := a.Function, b.Function
		if left.Variadic != right.Variadic || len(left.Params) != len(right.Params) ||
			!compatibleType(left.Result, right.Result, external, seen) {
			return false
		}
		for i, param := range left.Params {
			if !compatibleType(param.Typ.Unqualified(), right.Params[i].Typ.Unqualified(), external, seen) {
				return false
			}
		}
		return true
	default:
		a, b = a.Unqualified(), b.Unqualified()
		if a.IsInteger() && b.IsInteger() && a.Name == targetChar.Name && b.Name == targetChar.Name {
			// Plain char is one type whatever its signedness, which a unit may
			// override (-fsigned-char) while another keeps the default.
			a.Unsigned = b.Unsigned
		}
		return a == b
	}
}

// compositeCType follows 6.2.7, retaining the bounds and complete types
// supplied by compatible declarations. It leaves the source types intact.
func compositeCType(a, b CType) CType {
	var composition cTypeComposition
	return composition.merge(a, b)
}

type cTypeComposition struct {
	records map[[2]*CRecord]*CRecord
}

func (c *cTypeComposition) merge(a, b CType) CType {
	switch a.Kind {
	case CPointer, CArray:
		elem := c.merge(*a.Elem, *b.Elem)
		if a.IsArray() && !b.isIncompleteArray() {
			fixed := !b.IsVLA() && (a.isIncompleteArray() || a.IsVLA())
			moreSpecific := a.Bound != nil && a.Bound.Expr == nil && b.Bound != nil && b.Bound.Expr != nil
			if a.isIncompleteArray() || fixed || moreSpecific {
				a.Count, a.Bound, a.Name = b.Count, b.Bound, b.Name
			}
		}
		if elem != *a.Elem {
			a.Elem = &elem
		}
	case CRecordObject:
		a.Record = c.mergeRecords(a.Record, b.Record)
	case cFunction:
		signature := a.Function
		result := c.merge(signature.Result, b.Function.Result)
		var params []IntParameter
		for i, param := range signature.Params {
			merged := c.merge(param.Typ, b.Function.Params[i].Typ)
			if merged != param.Typ {
				if params == nil {
					params = append([]IntParameter(nil), signature.Params...)
				}
				params[i].Typ = merged
			}
		}
		if result != signature.Result || params != nil {
			if params == nil {
				params = signature.Params
			}
			a.Function = &CFunctionType{Result: result, Params: params, Variadic: signature.Variadic}
		}
	}
	return a
}

type CFunctionType struct {
	Result         CType
	Params         []IntParameter
	Variadic       bool
	parameterScope cParameterScope
}

func FunctionType(result CType, params []IntParameter, variadic bool) CType {
	return CType{
		Name:     derivedName("function returning ", result.Name, ""),
		Kind:     cFunction,
		Function: &CFunctionType{Result: result, Params: params, Variadic: variadic},
	}
}

func DeclarationFunctionType(decl *IntFunctionDecl) CType {
	params := make([]IntParameter, len(decl.Params))
	for i, typ := range decl.Params {
		params[i].Typ = typ
	}
	return FunctionType(decl.Result, params, decl.Variadic)
}

var (
	TargetVoid    = CType{Name: "void", Kind: cVoid}
	targetNullptr = CType{Name: "nullptr_t", Kind: CNullptr, Width: 64, Unsigned: true}
	TargetBool    = CType{Name: "bool", Width: 8, Unsigned: true}
	TargetFloat   = CType{Name: "float", Kind: CFloating, Width: 32}
	TargetDouble  = CType{Name: "double", Kind: CFloating, Width: 64}
)

func CommonArithmeticType(a, b CType) CType {
	a, b = a.Unqualified(), b.Unqualified()
	complex := a.IsComplex() || b.IsComplex()
	if a.IsComplex() {
		a = a.ComplexComponent()
	}
	if b.IsComplex() {
		b = b.ComplexComponent()
	}
	if complex {
		return ComplexType(CommonArithmeticType(a, b))
	}
	if a.IsLongDouble() {
		return a
	}
	if b.IsLongDouble() {
		return b
	}
	if isDouble(a) {
		return a
	}
	if isDouble(b) {
		return b
	}
	if a.IsFloating() || b.IsFloating() {
		return TargetFloat
	}
	return TargetCommonInt(a, b)
}

// isDouble reports whether t is double (of any target's layout).
func isDouble(t CType) bool { return t.Kind == CFloating && t.Width == 64 }

// IsIncompleteArray reports an array of unknown (or zero) constant length.
func (t CType) IsIncompleteArray() bool { return t.isIncompleteArray() }

// IsCompleteObject reports a complete object type.
func (t CType) IsCompleteObject() bool { return t.isCompleteObject() }
