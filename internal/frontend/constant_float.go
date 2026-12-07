package frontend

import (
	"fmt"
	"math"
	"math/big"
)

// EvaluateArithmeticConstant evaluates a static arithmetic initializer. Each
// floating operation is rounded to its declared type (FLT_EVAL_METHOD == 0).
func EvaluateArithmeticConstant(expr *IntExpression) (uint64, error) {
	if err := checkArithmeticConstantForm(expr); err != nil {
		return 0, err
	}
	return foldArithmeticConstant(expr)
}

func checkArithmeticConstantForm(expr *IntExpression) error {
	return checkArithmeticConstantFormEvaluated(expr, true)
}

func checkArithmeticConstantFormEvaluated(expr *IntExpression, evaluated bool) error {
	if expr == nil || !expr.Typ.IsArithmetic() {
		return fmt.Errorf("expected an arithmetic constant expression")
	}
	if _, ok, err := constexprScalar(expr); ok || err != nil {
		return err
	}
	switch expr.Op {
	case "literal", "float", "long_double":
		return nil
	case "cast":
		if expr.Left == nil || !expr.Left.Typ.IsArithmetic() {
			return fmt.Errorf("expected an arithmetic cast in a constant expression")
		}
	case ",":
		if evaluated {
			return fmt.Errorf("comma operator in evaluated constant expression")
		}
	case "&&", "||", "?:":
		if err := checkArithmeticConstantFormEvaluated(expr.Left, evaluated); err != nil {
			return err
		}
		rightEvaluated, otherEvaluated := evaluated, evaluated
		if evaluated {
			value, err := foldComplexArithmetic(expr.Left, expr.fenvRound)
			if err == nil {
				value, err = convertComplexConstant(value, TargetBool, expr.fenvRound)
			}
			if err == nil {
				truth := value.real.bits[0] != 0
				switch expr.Op {
				case "&&":
					rightEvaluated = truth
				case "||":
					rightEvaluated = !truth
				case "?:":
					rightEvaluated, otherEvaluated = truth, !truth
				}
			}
		}
		if err := checkArithmeticConstantFormEvaluated(expr.Right, rightEvaluated); err != nil {
			return err
		}
		if expr.Otherwise != nil {
			return checkArithmeticConstantFormEvaluated(expr.Otherwise, otherEvaluated)
		}
		return nil
	case "complex", "+", "-", "~", "!", "*", "/", "%", "&", "^", "|", "<<", ">>", "<", "<=", ">", ">=", "==", "!=":
	default:
		return fmt.Errorf("expected an integer constant expression or floating arithmetic constant expression")
	}
	for _, child := range []*IntExpression{expr.Left, expr.Right, expr.Otherwise} {
		if child != nil {
			if err := checkArithmeticConstantFormEvaluated(child, evaluated); err != nil {
				return err
			}
		}
	}
	return nil
}

func floatingValue(bits uint64, typ CType) float64 {
	if typ.Width == 32 {
		return float64(math.Float32frombits(uint32(bits)))
	}
	return math.Float64frombits(bits)
}
func convertArithmeticBits(bits uint64, from, to CType, modes ...FenvRounding) (uint64, error) {
	mode := roundingMode(modes)
	if to.IsBool() && from.IsArithmetic() {
		return constantBoolean(arithmeticNonzero(bits, from)), nil
	}
	if from.IsInteger() && to.IsInteger() {
		return convertIntBits(bits, from, to), nil
	}
	if from.IsInteger() && to.IsFloating() {
		return encodeFloat(new(big.Rat).SetInt(exactIntValue(bits, from)), false, to, mode)
	}
	if from.IsFloating() && to.IsFloating() {
		if from.Width == to.Width {
			return bits, nil
		}
		if f, special := nonfiniteFloatValue(wideArithmeticValue{typ: from, bits: [2]uint64{bits}}); special {
			return floatingValueBits(f, to)[0], nil
		}
		f := floatingValue(bits, from)
		r := new(big.Rat).SetFloat64(f)
		return encodeFloat(r, f == 0 && math.Signbit(f), to, mode)
	}
	if from.IsFloating() && to.IsInteger() {
		if _, special := nonfiniteFloatValue(wideArithmeticValue{typ: from, bits: [2]uint64{bits}}); special {
			return 0, fmt.Errorf("invalid floating to integer conversion")
		}
		f := floatingValue(bits, from)
		n, _ := new(big.Float).SetFloat64(f).Int(nil)
		modulus := intModulus(to)
		if to.Unsigned && (n.Sign() < 0 || n.Cmp(modulus) >= 0) {
			return 0, fmt.Errorf("floating constant is outside the range of %s", to.Name)
		}
		return constantBits(n, to)
	}
	return 0, fmt.Errorf("invalid arithmetic conversion")
}
func arithmeticNonzero(bits uint64, typ CType) bool {
	if typ.IsFloating() {
		return bits&(uint64(1)<<(typ.Width-1)-1) != 0
	}
	return bits != 0
}
func foldArithmeticConstant(expr *IntExpression, modes ...FenvRounding) (uint64, error) {
	if expr != nil && len(modes) != 0 {
		copyExpr := *expr
		copyExpr.fenvRound = modes[0]
		expr = &copyExpr
	}
	if containsComplex(expr) {
		v, err := foldComplexArithmetic(expr, expr.fenvRound)
		if err != nil {
			return 0, err
		}
		if expr.Typ.IsComplex() || expr.Typ.IsLongDouble() {
			return 0, fmt.Errorf("value requires wide representation")
		}
		return v.real.bits[0], nil
	}
	if containsLongDouble(expr) {
		v, err := foldWideArithmetic(expr, expr.fenvRound)
		if err != nil {
			return 0, err
		}
		if v.typ.IsLongDouble() {
			return 0, fmt.Errorf("long double value requires wide representation")
		}
		return v.bits[0], nil
	}
	if bits, ok, err := constexprScalar(expr); ok || err != nil {
		return bits, err
	}
	switch expr.Op {
	case "literal":
		return expr.Literal & IntMask(expr.Typ.Width), nil
	case "float":
		return expr.Literal, nil
	}
	left, err := foldArithmeticConstant(expr.Left, expr.fenvRound)
	if err != nil {
		return 0, err
	}
	switch expr.Op {
	case "cast":
		return convertArithmeticBits(left, expr.Left.Typ, expr.Typ, expr.fenvRound)
	case "!":
		return constantBoolean(!arithmeticNonzero(left, expr.Left.Typ)), nil
	case "&&":
		if !arithmeticNonzero(left, expr.Left.Typ) {
			return 0, nil
		}
	case "||":
		if arithmeticNonzero(left, expr.Left.Typ) {
			return 1, nil
		}
	case "?:":
		arm := expr.Right
		if !arithmeticNonzero(left, expr.Left.Typ) {
			arm = expr.Otherwise
		}
		v, err := foldArithmeticConstant(arm, expr.fenvRound)
		if err != nil {
			return 0, err
		}
		return convertArithmeticBits(v, arm.Typ, expr.Typ, expr.fenvRound)
	}
	var right uint64
	if expr.Right != nil {
		right, err = foldArithmeticConstant(expr.Right, expr.fenvRound)
		if err != nil {
			return 0, err
		}
	}
	if expr.Op == "&&" || expr.Op == "||" {
		return constantBoolean(arithmeticNonzero(right, expr.Right.Typ)), nil
	}
	// Reuse the integer evaluator after folding children. This also handles integer
	// operators whose operands contain floating comparisons or casts.
	if !expr.Left.Typ.IsFloating() && (expr.Right == nil || !expr.Right.Typ.IsFloating()) {
		copyExpr := *expr
		l := &IntExpression{Op: "literal", Typ: expr.Left.Typ, Literal: left}
		copyExpr.Left = l
		if expr.Right != nil {
			copyExpr.Right = &IntExpression{Op: "literal", Typ: expr.Right.Typ, Literal: right}
		}
		return foldIntConstant(&copyExpr)
	}
	common := expr.Typ
	if expr.Right != nil {
		common = CommonArithmeticType(expr.Left.Typ, expr.Right.Typ)
	}
	left, err = convertArithmeticBits(left, expr.Left.Typ, common, expr.fenvRound)
	if err != nil {
		return 0, err
	}
	if expr.Right == nil {
		switch expr.Op {
		case "+":
			return left, nil
		case "-":
			return negateFloatBits(common, [2]uint64{left})[0], nil
		}
		return 0, fmt.Errorf("invalid floating constant operator %q", expr.Op)
	}
	right, err = convertArithmeticBits(right, expr.Right.Typ, common, expr.fenvRound)
	if err != nil {
		return 0, err
	}
	a, specialA := nonfiniteFloatValue(wideArithmeticValue{typ: common, bits: [2]uint64{left}})
	b, specialB := nonfiniteFloatValue(wideArithmeticValue{typ: common, bits: [2]uint64{right}})
	if !specialA {
		a = floatingValue(left, common)
	}
	if !specialB {
		b = floatingValue(right, common)
	}
	if specialA || specialB {
		bits, err := foldNonfiniteFloatOperation(expr.Op, a, b, expr.Typ)
		return bits[0], err
	}
	switch expr.Op {
	case "+", "-", "*", "/":
		if expr.Op == "/" && b == 0 {
			// IEC 60559 (Annex F.8.5): the division is performed at
			// translation time and yields an infinity or a NaN.
			bits, err := foldNonfiniteFloatOperation("/", a, b, common)
			return bits[0], err
		}
		x, y := new(big.Rat).SetFloat64(a), new(big.Rat).SetFloat64(b)
		neg := false
		switch expr.Op {
		case "+":
			x.Add(x, y)
			neg = math.Signbit(a) && math.Signbit(b) || x.Sign() == 0 && math.Signbit(a) != math.Signbit(b) && expr.fenvRound == FenvDown
		case "-":
			x.Sub(x, y)
			neg = math.Signbit(a) && !math.Signbit(b) || x.Sign() == 0 && math.Signbit(a) == math.Signbit(b) && expr.fenvRound == FenvDown
		case "*":
			neg = math.Signbit(a) != math.Signbit(b)
			x.Mul(x, y)
		case "/":
			neg = math.Signbit(a) != math.Signbit(b)
			x.Quo(x, y)
		}
		return encodeFloat(x, neg, common, roundingMode([]FenvRounding{expr.fenvRound}))
	case "<":
		return constantBoolean(a < b), nil
	case "<=":
		return constantBoolean(a <= b), nil
	case ">":
		return constantBoolean(a > b), nil
	case ">=":
		return constantBoolean(a >= b), nil
	case "==":
		return constantBoolean(a == b), nil
	case "!=":
		return constantBoolean(a != b), nil
	}
	return 0, fmt.Errorf("invalid floating constant operator %q", expr.Op)
}
