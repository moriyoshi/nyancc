package frontend

import (
	"fmt"
	"math"
	"math/big"
)

type wideArithmeticValue struct {
	typ  CType
	bits [2]uint64
}

func containsLongDouble(expr *IntExpression) bool {
	if expr == nil {
		return false
	}
	return expr.Typ.IsLongDouble() || expr.Op == "long_double" || containsLongDouble(expr.Left) || containsLongDouble(expr.Right) || containsLongDouble(expr.Otherwise)
}

func wideRat(v wideArithmeticValue) (*big.Rat, bool, error) {
	if v.typ.IsLongDouble() {
		return DecodeLongDouble(v.bits, v.typ.LongDouble)
	}
	if v.typ.IsFloating() {
		f := floatingValue(v.bits[0], v.typ)
		r := new(big.Rat).SetFloat64(f)
		if r == nil {
			return nil, false, fmt.Errorf("non-finite floating constant")
		}
		return r, f == 0 && math.Signbit(f), nil
	}
	if v.typ.IsInteger() {
		return new(big.Rat).SetInt(exactIntValue(v.bits[0], v.typ)), false, nil
	}
	return nil, false, fmt.Errorf("expected arithmetic value")
}

func convertWide(v wideArithmeticValue, to CType, modes ...FenvRounding) (wideArithmeticValue, error) {
	mode := roundingMode(modes)
	out := wideArithmeticValue{typ: to}
	if !v.typ.IsLongDouble() && !to.IsLongDouble() {
		b, err := convertArithmeticBits(v.bits[0], v.typ, to, mode)
		out.bits[0] = b
		return out, err
	}
	if CompatibleCType(v.typ.Unqualified(), to.Unqualified()) {
		out.bits = v.bits
		return out, nil
	}
	if f, special := nonfiniteFloatValue(v); special {
		if to.IsBool() {
			out.bits[0] = 1
			return out, nil
		}
		if to.IsFloating() {
			out.bits = floatingValueBits(f, to)
			return out, nil
		}
		return out, fmt.Errorf("invalid floating to integer conversion")
	}
	r, negativeZero, err := wideRat(v)
	if err != nil {
		return out, err
	}
	if to.IsLongDouble() {
		out.bits, err = EncodeLongDouble(r, negativeZero, to.LongDouble, mode)
		return out, err
	}
	if to.IsBool() {
		out.bits[0] = constantBoolean(r.Sign() != 0)
		return out, nil
	}
	if to.IsInteger() {
		n := new(big.Int).Quo(r.Num(), r.Denom())
		if to.Unsigned && (n.Sign() < 0 || n.Cmp(intModulus(to)) >= 0) {
			return out, fmt.Errorf("floating constant is outside the range of %s", to.Name)
		}
		out.bits[0], err = constantBits(n, to)
		return out, err
	}
	if to.IsFloating() {
		out.bits[0], err = encodeFloat(r, negativeZero, to, mode)
		return out, err
	}

	return out, fmt.Errorf("invalid arithmetic conversion")
}

func wideNonzero(v wideArithmeticValue) (bool, error) {
	if _, special := nonfiniteFloatValue(v); special {
		return true, nil
	}
	r, _, err := wideRat(v)
	if err != nil {
		return false, err
	}
	return r.Sign() != 0, nil
}

func FoldLongDoubleConstant(expr *IntExpression, target CType) ([2]uint64, error) {
	if !target.IsLongDouble() {
		return [2]uint64{}, fmt.Errorf("expected long double target")
	}
	if err := checkArithmeticConstantForm(expr); err != nil {
		return [2]uint64{}, err
	}
	v, err := foldWideArithmetic(expr)
	if err != nil {
		return [2]uint64{}, err
	}
	v, err = convertWide(v, target, expr.fenvRound)
	return v.bits, err
}

func foldWideArithmetic(expr *IntExpression, modes ...FenvRounding) (wideArithmeticValue, error) {
	if expr != nil && len(modes) != 0 {
		copyExpr := *expr
		copyExpr.fenvRound = modes[0]
		expr = &copyExpr
	}
	if expr == nil {
		return wideArithmeticValue{}, fmt.Errorf("expected arithmetic constant expression")
	}
	out := wideArithmeticValue{typ: expr.Typ}
	if containsComplex(expr) {
		v, err := foldComplexArithmetic(expr, expr.fenvRound)
		if err != nil {
			return out, err
		}
		if expr.Typ.IsComplex() {
			return out, fmt.Errorf("complex value requires two components")
		}
		return v.real, nil
	}
	if !containsLongDouble(expr) {
		b, err := foldArithmeticConstant(expr, expr.fenvRound)
		out.bits[0] = b
		return out, err
	}
	if expr.Typ.IsLongDouble() {
		value, target, err := constantReference(expr)
		if err != nil {
			return out, err
		}
		if value != nil {
			for _, element := range value.elements {
				if element.Offset == target.offset && element.Field == target.field && !element.Clear {
					out.bits = element.Expr.LongDouble
					return out, nil
				}
			}
			return out, nil
		}
	}
	if expr.Op == "long_double" {
		out.bits = expr.LongDouble
		return out, nil
	}
	left, err := foldWideArithmetic(expr.Left, expr.fenvRound)
	if err != nil {
		return out, err
	}
	switch expr.Op {
	case "cast":
		return convertWide(left, expr.Typ, expr.fenvRound)
	case "!":
		b, err := wideNonzero(left)
		out.bits[0] = constantBoolean(!b)
		return out, err
	case "&&", "||":
		b, err := wideNonzero(left)
		if err != nil {
			return out, err
		}
		if expr.Op == "&&" && !b || expr.Op == "||" && b {
			out.bits[0] = constantBoolean(b)
			return out, nil
		}
	case "?:":
		b, err := wideNonzero(left)
		if err != nil {
			return out, err
		}
		arm := expr.Otherwise
		if b {
			arm = expr.Right
		}
		v, err := foldWideArithmetic(arm, expr.fenvRound)
		if err != nil {
			return out, err
		}
		return convertWide(v, expr.Typ, expr.fenvRound)
	}
	var right wideArithmeticValue
	if expr.Right != nil {
		right, err = foldWideArithmetic(expr.Right, expr.fenvRound)
		if err != nil {
			return out, err
		}
	}
	if expr.Op == "&&" || expr.Op == "||" {
		b, err := wideNonzero(right)
		out.bits[0] = constantBoolean(b)
		return out, err
	}
	common := expr.Left.Typ
	if expr.Right != nil {
		common = CommonArithmeticType(expr.Left.Typ, expr.Right.Typ)
	}
	if !common.IsLongDouble() {
		copyExpr := *expr
		l := &IntExpression{Typ: left.typ, Literal: left.bits[0], Op: "literal"}
		if left.typ.IsFloating() {
			l.Op = "float"
		}
		copyExpr.Left = l
		if expr.Right != nil {
			r := &IntExpression{Typ: right.typ, Literal: right.bits[0], Op: "literal"}
			if right.typ.IsFloating() {
				r.Op = "float"
			}
			copyExpr.Right = r
		}
		b, err := foldArithmeticConstant(&copyExpr)
		out.bits[0] = b
		return out, err
	}
	left, err = convertWide(left, common, expr.fenvRound)
	if err != nil {
		return out, err
	}
	if expr.Right == nil {
		switch expr.Op {
		case "+":
			return left, nil
		case "-":
			out.bits = negateFloatBits(common, left.bits)
			return out, nil
		}
		return out, fmt.Errorf("invalid floating constant operator %q", expr.Op)
	}
	right, err = convertWide(right, common, expr.fenvRound)
	if err != nil {
		return out, err
	}
	leftFP, leftSpecial := nonfiniteFloatValue(left)
	rightFP, rightSpecial := nonfiniteFloatValue(right)
	if leftSpecial || rightSpecial {
		if !leftSpecial {
			leftFP, err = finiteWideProxy(left)
		} else if !rightSpecial {
			rightFP, err = finiteWideProxy(right)
		}
		if err != nil {
			return out, err
		}
		out.bits, err = foldNonfiniteFloatOperation(expr.Op, leftFP, rightFP, expr.Typ)
		return out, err
	}
	a, an, err := wideRat(left)
	if err != nil {
		return out, err
	}
	b, bn, err := wideRat(right)
	if err != nil {
		return out, err
	}
	cmp := a.Cmp(b)
	switch expr.Op {
	case "<":
		out.bits[0] = constantBoolean(cmp < 0)
		return out, nil
	case "<=":
		out.bits[0] = constantBoolean(cmp <= 0)
		return out, nil
	case ">":
		out.bits[0] = constantBoolean(cmp > 0)
		return out, nil
	case ">=":
		out.bits[0] = constantBoolean(cmp >= 0)
		return out, nil
	case "==":
		out.bits[0] = constantBoolean(cmp == 0)
		return out, nil
	case "!=":
		out.bits[0] = constantBoolean(cmp != 0)
		return out, nil
	}
	negative := false
	switch expr.Op {
	case "+":
		as, bs := a.Sign() < 0 || an, b.Sign() < 0 || bn
		a.Add(a, b)
		negative = as && bs || a.Sign() == 0 && as != bs && expr.fenvRound == FenvDown
	case "-":
		as, bs := a.Sign() < 0 || an, b.Sign() < 0 || bn
		a.Sub(a, b)
		negative = as && !bs || a.Sign() == 0 && as == bs && expr.fenvRound == FenvDown
	case "*":
		negative = (a.Sign() < 0 || an) != (b.Sign() < 0 || bn)
		a.Mul(a, b)
	case "/":
		if b.Sign() == 0 {
			// IEC 60559 (Annex F.8.5): infinity or NaN, not a diagnostic.
			leftFP, err := finiteWideProxy(left)
			if err != nil {
				return out, err
			}
			rightFP, err := finiteWideProxy(right)
			if err != nil {
				return out, err
			}
			out.bits, err = foldNonfiniteFloatOperation("/", leftFP, rightFP, expr.Typ)
			return out, err
		}
		negative = (a.Sign() < 0 || an) != (b.Sign() < 0 || bn)
		a.Quo(a, b)
	default:
		return out, fmt.Errorf("invalid floating constant operator %q", expr.Op)
	}
	out.bits, err = EncodeLongDouble(a, negative, common.LongDouble, expr.fenvRound)
	return out, err
}

func finiteWideProxy(value wideArithmeticValue) (float64, error) {
	r, negativeZero, err := wideRat(value)
	if err != nil {
		return 0, err
	}
	if negativeZero {
		return math.Copysign(0, -1), nil
	}
	return float64(r.Sign()), nil
}
