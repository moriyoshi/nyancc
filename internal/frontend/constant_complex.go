package frontend

import (
	"fmt"
	"math/big"
)

// complexConstant stores each component in the same representation used by
// wideArithmeticValue, including both words of an extended-precision value.
type complexConstant struct {
	typ        CType
	real, imag wideArithmeticValue
}

func containsComplex(expr *IntExpression) bool {
	return expr != nil && (expr.Typ.IsComplex() || expr.Op == "complex" || containsComplex(expr.Left) || containsComplex(expr.Right) || containsComplex(expr.Otherwise))
}

func scalarConstantExpr(v wideArithmeticValue) *IntExpression {
	op := "literal"
	if v.typ.IsLongDouble() {
		op = "long_double"
	} else if v.typ.IsFloating() {
		op = "float"
	}
	return &IntExpression{Op: op, Typ: v.typ, Literal: v.bits[0], LongDouble: v.bits}
}

func complexScalarOp(op string, a, b wideArithmeticValue, typ CType, modes ...FenvRounding) (wideArithmeticValue, error) {
	e := &IntExpression{Op: op, Typ: typ, Left: scalarConstantExpr(a), fenvRound: roundingMode(modes)}
	if b.typ.Name != "" {
		e.Right = scalarConstantExpr(b)
	}
	return foldWideArithmetic(e)
}

func convertComplexConstant(v complexConstant, to CType, modes ...FenvRounding) (complexConstant, error) {
	out := complexConstant{typ: to}
	if !to.IsComplex() {
		if to.IsBool() {
			a, err := wideNonzero(v.real)
			if err != nil {
				return out, err
			}
			b := false
			if v.typ.IsComplex() {
				b, err = wideNonzero(v.imag)
				if err != nil {
					return out, err
				}
			}
			out.real = wideArithmeticValue{typ: to, bits: [2]uint64{constantBoolean(a || b)}}
			return out, nil
		}
		var err error
		out.real, err = convertWide(v.real, to, modes...)
		return out, err
	}
	component := to.ComplexComponent()
	var err error
	out.real, err = convertWide(v.real, component, modes...)
	if err != nil {
		return out, err
	}
	if v.typ.IsComplex() {
		out.imag, err = convertWide(v.imag, component, modes...)
	} else {
		out.imag = wideArithmeticValue{typ: component}
	}
	return out, err
}

func foldComplexConstant(expr *IntExpression, target CType) (complexConstant, error) {
	if err := checkArithmeticConstantForm(expr); err != nil {
		return complexConstant{}, err
	}
	v, err := foldComplexArithmetic(expr)
	if err != nil {
		return complexConstant{}, err
	}
	return convertComplexConstant(v, target, expr.fenvRound)
}

// exactComplexProduct handles operations whose intermediate products are too
// large or too small for the component format even though the result fits.
func exactComplexProduct(op string, a, b complexConstant, typ CType, mode FenvRounding) (complexConstant, error) {
	out := complexConstant{typ: typ}
	values := make([]*big.Rat, 4)
	for i, v := range []wideArithmeticValue{a.real, a.imag, b.real, b.imag} {
		r, _, err := wideRat(v)
		if err != nil {
			return out, err
		}
		values[i] = r
	}
	ar, ai, br, bi := values[0], values[1], values[2], values[3]
	mul := func(x, y *big.Rat) *big.Rat { return new(big.Rat).Mul(x, y) }
	var real, imag *big.Rat
	if op == "*" {
		real = new(big.Rat).Sub(mul(ar, br), mul(ai, bi))
		imag = new(big.Rat).Add(mul(ar, bi), mul(ai, br))
	} else {
		denom := new(big.Rat).Add(mul(br, br), mul(bi, bi))
		if denom.Sign() == 0 {
			return out, fmt.Errorf("division by zero in complex constant expression")
		}
		real = new(big.Rat).Quo(new(big.Rat).Add(mul(ar, br), mul(ai, bi)), denom)
		imag = new(big.Rat).Quo(new(big.Rat).Sub(mul(ai, br), mul(ar, bi)), denom)
	}
	ct := typ.ComplexComponent()
	encode := func(r *big.Rat) (wideArithmeticValue, error) {
		v := wideArithmeticValue{typ: ct}
		if ct.IsLongDouble() {
			bits, err := EncodeLongDouble(r, false, ct.LongDouble, mode)
			v.bits = bits
			return v, err
		}
		bits, err := encodeFloat(r, false, ct, mode)
		v.bits[0] = bits
		if err != nil {
			return v, err
		}
		return v, nil
	}
	var err error
	out.real, err = encode(real)
	if err != nil {
		return out, err
	}
	out.imag, err = encode(imag)
	return out, err
}

func foldComplexArithmetic(expr *IntExpression, modes ...FenvRounding) (complexConstant, error) {
	if expr != nil && len(modes) != 0 {
		copyExpr := *expr
		copyExpr.fenvRound = modes[0]
		expr = &copyExpr
	}
	if expr == nil {
		return complexConstant{}, fmt.Errorf("expected arithmetic constant expression")
	}
	if !containsComplex(expr) {
		v, err := foldWideArithmetic(expr, expr.fenvRound)
		return complexConstant{typ: expr.Typ, real: v, imag: wideArithmeticValue{typ: expr.Typ}}, err
	}
	out := complexConstant{typ: expr.Typ}
	if expr.Typ.IsComplex() {
		value, target, err := constantReference(expr)
		if err != nil {
			return out, err
		}
		if value != nil {
			for _, element := range value.elements {
				if element.Offset == target.offset && element.Field == target.field && !element.Clear {
					v, err := foldComplexArithmetic(element.Expr)
					if err != nil {
						return out, err
					}
					return convertComplexConstant(v, expr.Typ, expr.fenvRound)
				}
			}
			out.real.typ = expr.Typ.ComplexComponent()
			out.imag.typ = expr.Typ.ComplexComponent()
			return out, nil
		}
	}
	if expr.Op == "complex" {
		component := expr.Typ.ComplexComponent()
		a, err := foldComplexArithmetic(expr.Left, expr.fenvRound)
		if err != nil {
			return out, err
		}
		b, err := foldComplexArithmetic(expr.Right, expr.fenvRound)
		if err != nil {
			return out, err
		}
		out.real, err = convertWide(a.real, component, expr.fenvRound)
		if err != nil {
			return out, err
		}
		out.imag, err = convertWide(b.real, component, expr.fenvRound)
		return out, err
	}
	a, err := foldComplexArithmetic(expr.Left, expr.fenvRound)
	if err != nil {
		return out, err
	}
	if expr.Op == "cast" {
		return convertComplexConstant(a, expr.Typ, expr.fenvRound)
	}
	if expr.Op == "!" || expr.Op == "&&" || expr.Op == "||" || expr.Op == "?:" {
		a, err = convertComplexConstant(a, TargetBool, expr.fenvRound)
		if err != nil {
			return out, err
		}
		truth := a.real.bits[0] != 0
		if expr.Op == "!" {
			out.real = wideArithmeticValue{typ: expr.Typ, bits: [2]uint64{constantBoolean(!truth)}}
			return out, nil
		}
		if expr.Op == "?:" {
			arm := expr.Otherwise
			if truth {
				arm = expr.Right
			}
			v, err := foldComplexArithmetic(arm, expr.fenvRound)
			if err != nil {
				return out, err
			}
			return convertComplexConstant(v, expr.Typ, expr.fenvRound)
		}
		if expr.Op == "&&" && !truth || expr.Op == "||" && truth {
			out.real = wideArithmeticValue{typ: expr.Typ, bits: [2]uint64{constantBoolean(truth)}}
			return out, nil
		}
		b, err := foldComplexArithmetic(expr.Right, expr.fenvRound)
		if err != nil {
			return out, err
		}
		b, err = convertComplexConstant(b, TargetBool, expr.fenvRound)
		if err != nil {
			return out, err
		}
		out.real = wideArithmeticValue{typ: expr.Typ, bits: [2]uint64{b.real.bits[0]}}
		return out, nil
	}
	if expr.Right == nil && !expr.Typ.IsComplex() && !a.typ.IsComplex() {
		// a real operand that contains a complex subexpression, such as
		// -(float)CMPLX(1, 2) or ~(int)CMPLX(1, 2)
		e := &IntExpression{Op: expr.Op, Typ: expr.Typ, Left: scalarConstantExpr(a.real), fenvRound: expr.fenvRound}
		v, err := foldWideArithmetic(e)
		return complexConstant{typ: expr.Typ, real: v, imag: wideArithmeticValue{typ: expr.Typ}}, err
	}
	if expr.Right == nil {
		a, err = convertComplexConstant(a, expr.Typ, expr.fenvRound)
		if err != nil {
			return out, err
		}
		if expr.Op == "+" {
			return a, nil
		}
		if expr.Op == "-" {
			a.real, err = complexScalarOp("-", a.real, wideArithmeticValue{}, a.real.typ, expr.fenvRound)
			if err != nil {
				return out, err
			}
			if !a.typ.IsComplex() {
				return a, nil
			}
			a.imag, err = complexScalarOp("-", a.imag, wideArithmeticValue{}, a.imag.typ, expr.fenvRound)
			return a, err
		}
		return out, fmt.Errorf("invalid complex constant operator %q", expr.Op)
	}
	b, err := foldComplexArithmetic(expr.Right, expr.fenvRound)
	if err != nil {
		return out, err
	}
	if !a.typ.IsComplex() && !b.typ.IsComplex() {
		// both operands are real although a subexpression is complex
		e := &IntExpression{Op: expr.Op, Typ: expr.Typ, Left: scalarConstantExpr(a.real), Right: scalarConstantExpr(b.real), fenvRound: expr.fenvRound}
		v, err := foldWideArithmetic(e)
		return complexConstant{typ: expr.Typ, real: v, imag: wideArithmeticValue{typ: expr.Typ}}, err
	}
	leftComplex, rightComplex := a.typ.IsComplex(), b.typ.IsComplex()
	common := CommonArithmeticType(expr.Left.Typ, expr.Right.Typ)
	a, err = convertComplexConstant(a, common, expr.fenvRound)
	if err != nil {
		return out, err
	}
	b, err = convertComplexConstant(b, common, expr.fenvRound)
	if err != nil {
		return out, err
	}
	ct := common.ComplexComponent()
	op := func(op string, x, y wideArithmeticValue) (wideArithmeticValue, error) {
		return complexScalarOp(op, x, y, ct, expr.fenvRound)
	}
	if expr.Op == "==" || expr.Op == "!=" {
		x, err := complexScalarOp("==", a.real, b.real, expr.Typ, expr.fenvRound)
		if err != nil {
			return out, err
		}
		y, err := complexScalarOp("==", a.imag, b.imag, expr.Typ, expr.fenvRound)
		if err != nil {
			return out, err
		}
		eq := x.bits[0] != 0 && y.bits[0] != 0
		if expr.Op == "!=" {
			eq = !eq
		}
		out.real = wideArithmeticValue{typ: expr.Typ, bits: [2]uint64{constantBoolean(eq)}}
		return out, nil
	}
	if expr.Op == "+" || expr.Op == "-" {
		out.real, err = op(expr.Op, a.real, b.real)
		if err != nil {
			return out, err
		}
		switch {
		case !rightComplex:
			out.imag = a.imag
		case leftComplex:
			out.imag, err = op(expr.Op, a.imag, b.imag)
		case expr.Op == "-":
			out.imag, err = complexScalarOp("-", b.imag, wideArithmeticValue{}, ct, expr.fenvRound)
		default:
			out.imag = b.imag
		}
		return out, err
	}
	if (expr.Op == "*" && leftComplex != rightComplex) || (expr.Op == "/" && !rightComplex) {
		out.real, err = op(expr.Op, a.real, b.real)
		if err != nil {
			return out, err
		}
		if leftComplex {
			out.imag, err = op(expr.Op, a.imag, b.real)
		} else {
			out.imag, err = op(expr.Op, a.real, b.imag)
		}
		return out, err
	}
	if expr.Op != "*" && expr.Op != "/" {
		return out, fmt.Errorf("invalid complex constant operator %q", expr.Op)
	}
	if special, ok := specialComplexArithmetic(expr.Op, a, b, common); ok {
		return special, nil
	}
	fallback := func() (complexConstant, error) { return exactComplexProduct(expr.Op, a, b, common, expr.fenvRound) }
	finish := func() (complexConstant, error) {
		v, err := fallback()
		if err != nil {
			return v, err
		}
		// Exact rationals have no signed zero. Preserve the sign obtained by
		// component arithmetic when that arithmetic also yielded zero.
		for _, pair := range [][2]*wideArithmeticValue{{&v.real, &out.real}, {&v.imag, &out.imag}} {
			x, _, e1 := wideRat(*pair[0])
			y, _, e2 := wideRat(*pair[1])
			if e1 == nil && e2 == nil && x.Sign() == 0 && y.Sign() == 0 {
				*pair[0] = *pair[1]
			}
		}
		return v, nil
	}
	ac, err := op("*", a.real, b.real)
	if err != nil {
		return fallback()
	}
	bd, err := op("*", a.imag, b.imag)
	if err != nil {
		return fallback()
	}
	bc, err := op("*", a.imag, b.real)
	if err != nil {
		return fallback()
	}
	ad, err := op("*", a.real, b.imag)
	if err != nil {
		return fallback()
	}
	if expr.Op == "*" {
		out.real, err = op("-", ac, bd)
		if err != nil {
			return fallback()
		}
		out.imag, err = op("+", ad, bc)
		if err != nil {
			return fallback()
		}
		return finish()
	}
	out.real, err = op("+", ac, bd)
	if err != nil {
		return fallback()
	}
	out.imag, err = op("-", bc, ad)
	if err != nil {
		return fallback()
	}
	cc, err := op("*", b.real, b.real)
	if err != nil {
		return fallback()
	}
	dd, err := op("*", b.imag, b.imag)
	if err != nil {
		return fallback()
	}
	denom, err := op("+", cc, dd)
	if err != nil {
		return fallback()
	}
	out.real, err = op("/", out.real, denom)
	if err != nil {
		return fallback()
	}
	out.imag, err = op("/", out.imag, denom)
	if err != nil {
		return fallback()
	}
	return finish()
}
