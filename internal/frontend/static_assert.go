package frontend

import "strings"

// assert is a variadic macro, but its enabled expansion takes one scalar
// assignment-expression. Grouped commas remain part of that expression.
func (p *intParser) assertCondition() (*IntExpression, error) {
	pos := p.Position()
	p.at++
	if err := p.expect("("); err != nil {
		return nil, err
	}
	if p.peek() == ")" {
		return nil, pos.Errorf("assert requires exactly one argument")
	}
	condition, err := p.expression(1)
	if err != nil {
		return nil, err
	}
	if p.peek() == "," {
		return nil, pos.Errorf("assert requires exactly one argument")
	}
	if err := p.expect(")"); err != nil {
		return nil, err
	}
	condition = p.decay(condition)
	if !scalarCValue(condition) {
		return nil, pos.Errorf("assert requires a scalar argument")
	}
	return condition, nil
}

func (p *intParser) staticAssertion() error {
	pos := p.Position()
	p.at++
	if err := p.expect("("); err != nil {
		return err
	}
	condition, err := p.expression(2)
	if err != nil {
		return err
	}
	var message string
	if p.peek() == "," {
		p.at++
		start := p.at
		for p.at < len(p.tokens) && p.tokens[p.at].Kind == ppString {
			p.at++
		}
		if p.at == start {
			return p.Errorf("expected string literal in static assertion")
		}
		msgTokens := p.tokens[start:p.at]
		elem, units, err := decodeCStringLiterals(msgTokens, p.target)
		if err != nil {
			return err
		}
		var text strings.Builder
		if elem.Width == 8 {
			for _, unit := range units[:len(units)-1] {
				text.WriteByte(byte(unit))
			}
		} else {
			for _, token := range msgTokens {
				text.WriteString(token.Text)
			}
		}
		message = text.String()
	}
	if err := p.expect(")"); err != nil {
		return err
	}
	if err := p.expect(";"); err != nil {
		return err
	}
	if !condition.Typ.IsInteger() {
		return pos.Errorf("static assertion requires an integer constant expression")
	}
	value, err := EvaluateIntConstant(condition)
	if err != nil {
		return pos.Errorf("invalid static assertion: %v", err)
	}
	if value == 0 {
		if message != "" {
			return pos.Errorf("static assertion failed: %s", message)
		}
		return pos.Errorf("static assertion failed")
	}
	return nil
}
