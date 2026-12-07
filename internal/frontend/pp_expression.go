package frontend

import (
	"fmt"
	"strings"
)

type ppValue struct {
	bits     uint64
	unsigned bool
}

type ppExprParser struct {
	tokens []PpToken
	i      int
	target Target
	at     SourcePosition // The directive, for errors after the last token.
}

func (p *ppExprParser) peek(s string) bool {
	return p.i < len(p.tokens) && p.tokens[p.i].Text == s
}

func (p *ppExprParser) take(s string) bool {
	if p.peek(s) {
		p.i++
		return true
	}
	return false
}

func (p *ppExprParser) err(format string, args ...any) error {
	if p.i < len(p.tokens) {
		return p.tokens[p.i].Pos.Errorf(format, args...)
	}
	if len(p.tokens) > 0 {
		return p.tokens[len(p.tokens)-1].Pos.Errorf(format, args...)
	}
	if p.at.Name != "" {
		return p.at.Errorf(format, args...)
	}
	return fmt.Errorf(format, args...)
}

func ppBool(v bool) ppValue {
	if v {
		return ppValue{bits: 1}
	}
	return ppValue{}
}

func ppPrecedence(op string) int {
	switch op {
	case "||":
		return 1
	case "&&":
		return 2
	case "|":
		return 3
	case "^":
		return 4
	case "&":
		return 5
	case "==", "!=":
		return 6
	case "<", ">", "<=", ">=":
		return 7
	case "<<", ">>":
		return 8
	case "+", "-":
		return 9
	case "*", "/", "%":
		return 10
	}
	return 0
}

func (p *ppExprParser) primary(active bool) (ppValue, error) {
	if p.i >= len(p.tokens) {
		return ppValue{}, p.err("expected expression")
	}
	t := p.tokens[p.i]
	if t.Text == "+" || t.Text == "-" || t.Text == "!" || t.Text == "~" {
		p.i++
		v, err := p.primary(active)
		if err != nil {
			return v, err
		}
		switch t.Text {
		case "-":
			if active && !v.unsigned && v.bits == 1<<63 {
				return v, t.Pos.Errorf("signed negation overflow in preprocessing expression")
			}
			v.bits = -v.bits
		case "~":
			v.bits = ^v.bits
		case "!":
			v = ppBool(v.bits == 0)
		}
		return v, nil
	}
	if p.take("(") {
		v, err := p.expression(active)
		if err != nil {
			return v, err
		}
		if !p.take(")") {
			return ppValue{}, p.err("expected ')'")
		}
		return v, nil
	}
	p.i++
	switch t.Kind {
	case ppIdentifier:
		return ppBool(t.Text == "true"), nil
	case PpNumber:
		n, typ, err := ParseIntLiteral(t)
		if err != nil {
			return ppValue{}, err
		}
		// Integer constants in preprocessing expressions use intmax_t and
		// uintmax_t in place of the normal signed and unsigned types.
		s := strings.ToLower(t.Text)
		explicitUnsigned := strings.Contains(s, "u")
		unsigned := explicitUnsigned || typ.Unsigned && n > uint64(1<<63-1)
		return ppValue{bits: n, unsigned: unsigned}, nil
	case ppCharacter:
		n, typ, err := parseCharacterConstant(t, p.target)
		if err != nil {
			return ppValue{}, err
		}
		return ppValue{bits: n, unsigned: typ.Unsigned}, nil
	default:
		return ppValue{}, t.Pos.Errorf("expected expression, got %q", t.Text)
	}
}

func ppBinary(op string, a, b ppValue, active bool) (ppValue, error) {
	unsigned := a.unsigned || b.unsigned
	result := ppValue{unsigned: unsigned}
	if op == "<<" || op == ">>" {
		result.unsigned = a.unsigned
	}
	switch op {
	case "&&":
		return ppBool(a.bits != 0 && b.bits != 0), nil
	case "||":
		return ppBool(a.bits != 0 || b.bits != 0), nil
	case "==":
		return ppBool(a.bits == b.bits), nil
	case "!=":
		return ppBool(a.bits != b.bits), nil
	case "<", "<=", ">", ">=":
		less, equal := false, a.bits == b.bits
		if unsigned {
			less = a.bits < b.bits
		} else {
			less = int64(a.bits) < int64(b.bits)
		}
		switch op {
		case "<":
			return ppBool(less), nil
		case "<=":
			return ppBool(less || equal), nil
		case ">":
			return ppBool(!less && !equal), nil
		default:
			return ppBool(!less), nil
		}
	case "+":
		result.bits = a.bits + b.bits
		if active && !unsigned && (a.bits^result.bits)&(b.bits^result.bits)&(1<<63) != 0 {
			return result, fmt.Errorf("signed addition overflow in preprocessing expression")
		}
	case "-":
		result.bits = a.bits - b.bits
		if active && !unsigned && (a.bits^b.bits)&(a.bits^result.bits)&(1<<63) != 0 {
			return result, fmt.Errorf("signed subtraction overflow in preprocessing expression")
		}
	case "*":
		result.bits = a.bits * b.bits
		if active && !unsigned && b.bits != 0 &&
			(int64(a.bits) == -1<<63 && int64(b.bits) == -1 || int64(result.bits)/int64(b.bits) != int64(a.bits)) {
			return result, fmt.Errorf("signed multiplication overflow in preprocessing expression")
		}
	case "&":
		result.bits = a.bits & b.bits
	case "|":
		result.bits = a.bits | b.bits
	case "^":
		result.bits = a.bits ^ b.bits
	case "/", "%":
		if b.bits == 0 {
			if active {
				return result, fmt.Errorf("division by zero in preprocessing expression")
			}
			return result, nil
		}
		if !unsigned && int64(a.bits) == -1<<63 && int64(b.bits) == -1 {
			if active {
				return result, fmt.Errorf("signed division overflow in preprocessing expression")
			}
			return result, nil
		}
		if unsigned {
			if op == "/" {
				result.bits = a.bits / b.bits
			} else {
				result.bits = a.bits % b.bits
			}
		} else {
			if op == "/" {
				result.bits = uint64(int64(a.bits) / int64(b.bits))
			} else {
				result.bits = uint64(int64(a.bits) % int64(b.bits))
			}
		}
	case "<<", ">>":
		if b.bits >= 64 {
			if active {
				return result, fmt.Errorf("invalid shift count in preprocessing expression")
			}
			return result, nil
		}
		if op == "<<" {
			if active && !a.unsigned && (int64(a.bits) < 0 || a.bits > uint64(1<<63-1)>>b.bits) {
				return result, fmt.Errorf("invalid signed left shift in preprocessing expression")
			}
			result.bits = a.bits << b.bits
		} else if a.unsigned {
			result.bits = a.bits >> b.bits
		} else {
			result.bits = uint64(int64(a.bits) >> b.bits)
		}
	}
	return result, nil
}

func (p *ppExprParser) binary(min int, active bool) (ppValue, error) {
	left, err := p.primary(active)
	if err != nil {
		return left, err
	}
	for p.i < len(p.tokens) {
		opToken := p.tokens[p.i]
		op := opToken.Text
		prec := ppPrecedence(op)
		if prec < min {
			break
		}
		p.i++
		rightActive := active && !(op == "&&" && left.bits == 0 || op == "||" && left.bits != 0)
		right, err := p.binary(prec+1, rightActive)
		if err != nil {
			return left, err
		}
		left, err = ppBinary(op, left, right, active)
		if err != nil {
			return left, opToken.Pos.Errorf("%v", err)
		}
	}
	return left, nil
}

func (p *ppExprParser) conditional(active bool) (ppValue, error) {
	cond, err := p.binary(1, active)
	if err != nil || !p.take("?") {
		return cond, err
	}
	yes, err := p.expression(active && cond.bits != 0)
	if err != nil {
		return yes, err
	}
	if !p.take(":") {
		return ppValue{}, p.err("expected ':'")
	}
	no, err := p.conditional(active && cond.bits == 0)
	if err != nil {
		return no, err
	}
	result := no
	if cond.bits != 0 {
		result = yes
	}
	result.unsigned = yes.unsigned || no.unsigned
	return result, nil
}

// The comma operator is permitted in constant expressions only in an
// unevaluated subexpression. Its right operand determines the resulting type.
func (p *ppExprParser) expression(active bool) (ppValue, error) {
	value, err := p.conditional(active)
	if err != nil {
		return value, err
	}
	for p.peek(",") {
		comma := p.tokens[p.i]
		p.i++
		if active {
			return value, comma.Pos.Errorf("comma operator in evaluated preprocessing expression")
		}
		value, err = p.conditional(false)
		if err != nil {
			return value, err
		}
	}
	return value, nil
}

func evaluatePPCondition(tokens []PpToken, target Target, at SourcePosition) (bool, error) {
	p := ppExprParser{tokens: tokens, target: target, at: at}
	value, err := p.conditional(true)
	if err != nil {
		return false, err
	}
	if p.i != len(tokens) {
		return false, p.err("unexpected token %q in preprocessing expression", tokens[p.i].Text)
	}
	return value.bits != 0, nil
}
