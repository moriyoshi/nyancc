package frontend

import (
	"fmt"
	"math/big"
)

// EvaluateIntConstant folds the ordinary integer arithmetic accepted in
// static initializers. It checks the form before evaluating so short-circuit
// evaluation can skip arithmetic faults, but cannot hide a nonconstant operand.
func EvaluateIntConstant(expr *IntExpression) (uint64, error) {
	if err := checkIntConstantForm(expr); err != nil {
		return 0, err
	}
	return foldIntConstant(expr)
}

func checkIntConstantForm(expr *IntExpression) error {
	return checkIntConstantFormEvaluated(expr, true)
}

// Integer constant expressions may contain a comma operator only in a
// subexpression that is not evaluated. Its operands must still satisfy the
// integer constant expression operand constraints.
func checkIntConstantFormEvaluated(expr *IntExpression, evaluated bool) error {
	if _, ok, err := constexprScalar(expr); ok || err != nil {
		if ok && !expr.Typ.IsInteger() {
			return fmt.Errorf("expected an integer constant expression")
		}
		return err
	}
	switch expr.Op {
	case "literal":
		if !expr.Typ.IsInteger() {
			return fmt.Errorf("expected an integer constant expression")
		}
		return nil
	case "cast":
		if expr.Typ.IsInteger() && expr.Left.Typ.IsComplex() {
			value, _, err := constantReference(expr.Left)
			if err != nil {
				return err
			}
			if value != nil {
				return nil
			}
		}
		if expr.Typ.IsInteger() && expr.Left.Typ.IsFloating() {
			if expr.Left.Op == "float" || expr.Left.Op == "long_double" {
				return nil
			}
			if _, ok, err := constexprScalar(expr.Left); ok || err != nil {
				return err
			}
		}
		if !expr.Typ.IsInteger() || !expr.Left.Typ.IsInteger() {
			return fmt.Errorf("expected an arithmetic cast in an integer constant expression")
		}
		return checkIntConstantFormEvaluated(expr.Left, evaluated)
	case ",":
		if evaluated {
			return fmt.Errorf("comma operator in evaluated constant expression")
		}
		if err := checkIntConstantFormEvaluated(expr.Left, false); err != nil {
			return err
		}
		return checkIntConstantFormEvaluated(expr.Right, false)
	case "&&", "||", "?:":
		if err := checkIntConstantFormEvaluated(expr.Left, evaluated); err != nil {
			return err
		}
		rightEvaluated, otherEvaluated := evaluated, evaluated
		if evaluated {
			if value, err := foldIntConstant(expr.Left); err == nil {
				switch expr.Op {
				case "&&":
					rightEvaluated = value != 0
				case "||":
					rightEvaluated = value == 0
				case "?:":
					rightEvaluated, otherEvaluated = value != 0, value == 0
				}
			}
		}
		if err := checkIntConstantFormEvaluated(expr.Right, rightEvaluated); err != nil {
			return err
		}
		if expr.Otherwise != nil {
			return checkIntConstantFormEvaluated(expr.Otherwise, otherEvaluated)
		}
		return nil
	case "+", "-", "~", "!", "*", "/", "%", "&", "^", "|", "<<", ">>",
		"<", "<=", ">", ">=", "==", "!=":
		for _, child := range []*IntExpression{expr.Left, expr.Right, expr.Otherwise} {
			if child != nil {
				if err := checkIntConstantFormEvaluated(child, evaluated); err != nil {
					return err
				}
			}
		}
		return nil
	default:
		return fmt.Errorf("expected an integer constant expression")
	}
}

func IntMask(width int) uint64 {
	return (uint64(1) << width) - 1
}

func convertIntBits(bits uint64, from, to TargetInt) uint64 {
	mask := IntMask(from.Width)
	if to.IsBool() {
		return constantBoolean(bits&mask != 0)
	}
	bits &= mask
	if !from.Unsigned && bits&(uint64(1)<<(from.Width-1)) != 0 {
		bits |= ^mask
	}
	return bits & IntMask(to.Width)
}

func intModulus(typ TargetInt) *big.Int {
	return new(big.Int).Lsh(big.NewInt(1), uint(typ.Width))
}

func exactIntValue(bits uint64, typ TargetInt) *big.Int {
	bits &= IntMask(typ.Width)
	n := new(big.Int).SetUint64(bits)
	if !typ.Unsigned && bits&(uint64(1)<<(typ.Width-1)) != 0 {
		n.Sub(n, intModulus(typ))
	}
	return n
}

func constantBits(value *big.Int, typ TargetInt) (uint64, error) {
	modulus := intModulus(typ)
	if !typ.Unsigned {
		bound := new(big.Int).Rsh(new(big.Int).Set(modulus), 1)
		if value.Cmp(bound) >= 0 || value.Cmp(bound.Neg(bound)) < 0 {
			return 0, fmt.Errorf("integer constant expression is outside the range of %s", typ.Name)
		}
	}
	return value.Mod(value, modulus).Uint64(), nil
}

func constantBoolean(value bool) uint64 {
	if value {
		return 1
	}
	return 0
}

func foldIntConstant(expr *IntExpression) (uint64, error) {
	if bits, ok, err := constexprScalar(expr); ok || err != nil {
		return bits, err
	}
	if expr.Op == "literal" {
		return expr.Literal & IntMask(expr.Typ.Width), nil
	}
	if expr.Op == "cast" && expr.Left.Typ.IsComplex() {
		v, err := foldComplexArithmetic(expr.Left)
		if err != nil {
			return 0, err
		}
		v, err = convertComplexConstant(v, expr.Typ, expr.fenvRound)
		return v.real.bits[0], err
	}
	if expr.Op == "cast" && expr.Left.Typ.IsLongDouble() {
		v, err := foldWideArithmetic(expr)
		return v.bits[0], err
	}
	if expr.Op == "cast" && expr.Left.Typ.IsFloating() {
		bits, err := foldArithmeticConstant(expr.Left)
		if err != nil {
			return 0, err
		}
		return convertArithmeticBits(bits, expr.Left.Typ, expr.Typ)
	}
	left, err := foldIntConstant(expr.Left)
	if err != nil {
		return 0, err
	}
	switch expr.Op {
	case "!":
		return constantBoolean(left == 0), nil
	case "cast":
		return convertIntBits(left, expr.Left.Typ, expr.Typ), nil
	case "?:":
		arm := expr.Right
		if left == 0 {
			arm = expr.Otherwise
		}
		value, err := foldIntConstant(arm)
		return convertIntBits(value, arm.Typ, expr.Typ), err
	case "&&":
		if left == 0 {
			return 0, nil
		}
		right, err := foldIntConstant(expr.Right)
		return constantBoolean(right != 0), err
	case "||":
		if left != 0 {
			return 1, nil
		}
		right, err := foldIntConstant(expr.Right)
		return constantBoolean(right != 0), err
	}
	if expr.Right == nil {
		bits := convertIntBits(left, expr.Left.Typ, expr.Typ)
		switch expr.Op {
		case "+":
			return bits, nil
		case "-":
			n := exactIntValue(bits, expr.Typ)
			return constantBits(n.Neg(n), expr.Typ)
		case "~":
			return ^bits & IntMask(expr.Typ.Width), nil
		}
	}
	right, err := foldIntConstant(expr.Right)
	if err != nil {
		return 0, err
	}
	switch expr.Op {
	case "<<", ">>":
		amount := convertIntBits(right, expr.Right.Typ, TargetPromote(expr.Right.Typ))
		if amount >= uint64(expr.Typ.Width) {
			return 0, fmt.Errorf("invalid constant shift count")
		}
		left = convertIntBits(left, expr.Left.Typ, expr.Typ)
		n := exactIntValue(left, expr.Typ)
		if expr.Op == ">>" {
			return constantBits(n.Rsh(n, uint(amount)), expr.Typ)
		}
		if n.Sign() < 0 {
			return 0, fmt.Errorf("left shift of a negative constant")
		}
		return constantBits(n.Lsh(n, uint(amount)), expr.Typ)
	case "<", "<=", ">", ">=", "==", "!=":
		common := TargetCommonInt(expr.Left.Typ, expr.Right.Typ)
		left = convertIntBits(left, expr.Left.Typ, common)
		right = convertIntBits(right, expr.Right.Typ, common)
		return compareIntConstants(expr.Op, left, right, common), nil
	}

	left = convertIntBits(left, expr.Left.Typ, expr.Typ)
	right = convertIntBits(right, expr.Right.Typ, expr.Typ)
	switch expr.Op {
	case "&":
		return left & right, nil
	case "^":
		return left ^ right, nil
	case "|":
		return left | right, nil
	}
	a, b := exactIntValue(left, expr.Typ), exactIntValue(right, expr.Typ)
	switch expr.Op {
	case "+":
		return constantBits(a.Add(a, b), expr.Typ)
	case "-":
		return constantBits(a.Sub(a, b), expr.Typ)
	case "*":
		return constantBits(a.Mul(a, b), expr.Typ)
	case "/", "%":
		if b.Sign() == 0 {
			return 0, fmt.Errorf("division by zero in integer constant expression")
		}
		remainder := new(big.Int)
		quotient, remainder := a.QuoRem(a, b, remainder)
		bits, err := constantBits(quotient, expr.Typ)
		if expr.Op == "/" || err != nil {
			return bits, err
		}
		return constantBits(remainder, expr.Typ)
	default:
		return 0, fmt.Errorf("unsupported constant operator %q", expr.Op)
	}
}

func compareIntConstants(op string, left, right uint64, typ TargetInt) uint64 {
	order := exactIntValue(left, typ).Cmp(exactIntValue(right, typ))
	switch op {
	case "<":
		return constantBoolean(order < 0)
	case "<=":
		return constantBoolean(order <= 0)
	case ">":
		return constantBoolean(order > 0)
	case ">=":
		return constantBoolean(order >= 0)
	case "==":
		return constantBoolean(order == 0)
	case "!=":
		return constantBoolean(order != 0)
	default:
		panic("non-comparison constant operator")
	}
}
