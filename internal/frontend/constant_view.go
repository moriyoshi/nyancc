package frontend

import (
	"math"
	"math/big"
)

// ConstantKind is the representation of a ConstantValue.
type ConstantKind uint8

const (
	ConstantInt ConstantKind = iota + 1
	ConstantFloat
	ConstantString
)

// ConstantValue is a constant folded by the parser: an integer (any width the
// type has, signed or not), a finite floating value held exactly, or a string.
type ConstantValue struct {
	Kind ConstantKind
	Int  *big.Int
	// Float is the exact value of a finite float, double or long double; Bits
	// is the precision of its type in bits (24, 53, 64 or 113).
	Float  *big.Float
	Bits   int
	String string
}

// ConstantValue returns the value of an expression that the parser folded to
// a literal. Anything else (not folded, infinite or NaN, an address) reports
// false.
func (e *IntExpression) ConstantValue() (ConstantValue, bool) {
	if e == nil {
		return ConstantValue{}, false
	}
	switch e.Op {
	case "literal":
		if e.Typ.Kind == CInteger && e.Typ.Width > 0 && e.Typ.Width <= 64 {
			return ConstantValue{Kind: ConstantInt, Int: exactIntValue(e.Literal, e.Typ)}, true
		}
	case "float":
		var f float64
		bits := 53
		switch e.Typ.Width {
		case 32:
			f, bits = float64(math.Float32frombits(uint32(e.Literal))), 24
		case 64:
			f = math.Float64frombits(e.Literal)
		default:
			return ConstantValue{}, false
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return ConstantValue{}, false
		}
		return ConstantValue{Kind: ConstantFloat, Float: new(big.Float).SetPrec(64).SetFloat64(f), Bits: bits}, true
	case "long_double":
		r, _, err := DecodeLongDouble(e.LongDouble, e.Typ.LongDouble)
		if err != nil {
			return ConstantValue{}, false
		}
		bits := 64
		if e.Typ.LongDouble == LongDoubleBinary128 {
			bits = 113
		}
		return ConstantValue{Kind: ConstantFloat, Float: new(big.Float).SetPrec(uint(bits) + 1).SetRat(r), Bits: bits}, true
	}
	return ConstantValue{}, false
}

// IsDefinition reports a definition: an initializer, or a tentative
// definition that no extern declaration followed.
func (o *IntObjectDecl) IsDefinition() bool { return hasObjectInitializer(o) || o.tentative }

// HasInitializer reports that the declaration carries an initializer.
func (o *IntObjectDecl) HasInitializer() bool { return hasObjectInitializer(o) }

// ConstantValue returns the value of an object initialized with a constant
// scalar, or the contents of a char array initialized with a string, up to the
// first null character.
func (o *IntObjectDecl) ConstantValue() (ConstantValue, bool) {
	if o.Initializer != nil {
		if v, ok := o.Initializer.ConstantValue(); ok {
			return v, true
		}
		if t := o.Initializer.Typ; t.Kind == CInteger && t.Width > 0 && t.Width <= 64 {
			if bits, err := EvaluateIntConstant(o.Initializer); err == nil {
				return ConstantValue{Kind: ConstantInt, Int: exactIntValue(bits, t)}, true
			}
		}
		return ConstantValue{}, false
	}
	if o.Typ.IsArray() && o.Typ.Elem != nil && o.Typ.Elem.Kind == CInteger && o.Typ.Elem.Width == 8 && len(o.ArrayInit) > 0 {
		var b []byte
		for _, el := range o.ArrayInit {
			if el.Clear || el.Expr == nil || el.Expr.Op != "literal" || el.Offset != len(b) {
				break
			}
			if el.Expr.Literal == 0 {
				return ConstantValue{Kind: ConstantString, String: string(b)}, true
			}
			b = append(b, byte(el.Expr.Literal))
		}
		if len(b) > 0 {
			return ConstantValue{Kind: ConstantString, String: string(b)}, true
		}
	}
	return ConstantValue{}, false
}
