package frontend

import "maps"

// switchLabels tracks the labels associated with one enclosing switch.
type switchLabels struct {
	typ        TargetInt
	values     map[uint64]bool
	hasDefault bool
	vmScope    map[int]string
}

func (p *intParser) switchStatement(pos SourcePosition) (*IntStatement, error) {
	popScope := p.pushBlockScope()
	defer popScope()
	p.at++
	if err := p.expect("("); err != nil {
		return nil, err
	}
	control, err := p.fullExpression()
	if err != nil {
		return nil, err
	}
	if !control.Typ.IsInteger() {
		return nil, p.Errorf("switch expression must have integer type")
	}
	control = promoteCInteger(p.decay(control))
	if err := p.expect(")"); err != nil {
		return nil, err
	}
	labels := &switchLabels{typ: control.Typ, values: make(map[uint64]bool), vmScope: p.vmScopeSnapshot()}
	p.switchLabels = append(p.switchLabels, labels)
	body, err := p.secondaryBlock()
	p.switchLabels = p.switchLabels[:len(p.switchLabels)-1]
	if err != nil {
		return nil, err
	}
	if err := validateSwitchFallthrough(body, nil); err != nil {
		return nil, err
	}
	return &IntStatement{Op: "switch", Pos: pos, Expr: control, ThenBranch: body}, nil
}

func (p *intParser) compoundStatement(parameters cParameterScope) (*IntStatement, error) {
	pos := p.Position()
	mode, round := p.fenvAccess, p.fenvRound
	defer func() { p.fenvAccess, p.fenvRound = mode, round }()
	p.at++ // {
	s := &IntStatement{Op: "block", Pos: pos, FenvAccess: mode, FenvRound: round}
	popScope := p.pushBlockScope()
	defer popScope()
	maps.Copy(p.tags[len(p.tags)-1], parameters.tags)
	if len(parameters.enumerators) != 0 {
		maps.Copy(p.currentEnumScope(), parameters.enumerators)
	}
	prologue := true
	for p.peek() != "}" {
		if p.at < len(p.tokens) && p.tokens[p.at].Kind == ppPragma {
			if !prologue {
				return nil, p.Errorf("floating-point pragma must precede declarations and statements")
			}
			p.consumeFenvPragma()
			continue
		}
		prologue = false
		if p.peek() == "" {
			return nil, p.Errorf("expected %q, got end of input", "}")
		}
		if p.peek() == "case" || p.peek() == "default" || p.startsNamedLabel() || p.startsAttributedLabel() {
			var label *IntStatement
			var err error
			if p.startsAttributedLabel() {
				label, err = p.attributedLabel()
			} else if p.startsNamedLabel() {
				label, err = p.namedLabel()
			} else {
				label, err = p.currentSwitchLabel()
			}
			if err != nil {
				return nil, err
			}
			label.FenvAccess = p.fenvAccess
			label.FenvRound = p.fenvRound
			s.Statements = append(s.Statements, label)
			continue
		}
		if p.peek() == "static_assert" || p.peek() == "_Static_assert" {
			pos := p.Position()
			if err := p.staticAssertion(); err != nil {
				return nil, err
			}
			if len(p.switchLabels) != 0 {
				s.Statements = append(s.Statements, &IntStatement{Op: "empty", Pos: pos})
			}
			continue
		}
		if p.startsBlockDeclaration() {
			pos := p.Position()
			decls, err := p.declaration()
			if err != nil {
				return nil, err
			}
			if len(p.switchLabels) != 0 && len(decls) == 0 {
				decls = []*IntStatement{{Op: "empty", Pos: pos}}
			}
			for _, decl := range decls {
				decl.FenvAccess = p.fenvAccess
				decl.FenvRound = p.fenvRound
			}
			s.Statements = append(s.Statements, decls...)
			continue
		}
		child, err := p.statement()
		if err != nil {
			return nil, err
		}
		s.Statements = append(s.Statements, child)
	}
	p.at++
	return s, nil
}

func (p *intParser) switchLabel(labels *switchLabels) (*IntStatement, error) {
	pos, op := p.Position(), p.peek()
	if p.inDefer > 0 {
		return nil, pos.Errorf("a defer statement cannot contain %s", op)
	}
	if name, ok := vmScopeEntered(labels.vmScope, p.vmScopeSnapshot()); ok {
		return nil, pos.Errorf("%s label enters %s", op, describeScopeEntered(name))
	}
	p.at++
	s := &IntStatement{Op: op, Pos: pos}
	if op == "default" {
		if labels.hasDefault {
			return nil, pos.Errorf("duplicate default label")
		}
		labels.hasDefault = true
	} else {
		expr, err := p.expression(2)
		if err != nil {
			return nil, err
		}
		if !expr.Typ.IsInteger() {
			return nil, pos.Errorf("case requires an integer constant expression")
		}
		bits, err := EvaluateIntConstant(expr)
		if err != nil {
			return nil, pos.Errorf("invalid case constant: %v", err)
		}
		s.CaseValue = convertIntBits(bits, expr.Typ, labels.typ)
		if labels.values[s.CaseValue] {
			return nil, pos.Errorf("duplicate case value")
		}
		labels.values[s.CaseValue] = true
	}
	if err := p.expect(":"); err != nil {
		return nil, err
	}
	return s, nil
}

func (p *intParser) currentSwitchLabel() (*IntStatement, error) {
	if len(p.switchLabels) == 0 {
		return nil, p.Errorf("%s label outside switch", p.peek())
	}
	return p.switchLabel(p.switchLabels[len(p.switchLabels)-1])
}

func (p *intParser) startsNamedLabel() bool {
	return p.at+1 < len(p.tokens) && p.tokens[p.at].Kind == ppIdentifier && !isCKeyword(p.peek()) && p.tokens[p.at+1].Text == ":"
}

func (p *intParser) namedLabel() (*IntStatement, error) {
	pos, name := p.Position(), p.peek()
	if p.inDefer > 0 {
		return nil, pos.Errorf("a defer statement cannot contain a label")
	}
	if _, exists := p.labels[name]; exists {
		return nil, pos.Errorf("duplicate label %q", name)
	}
	p.labels[name] = pos
	p.vmLabelScopes[name] = p.vmScopeSnapshot()
	p.at += 2
	return &IntStatement{Op: "label", Pos: pos, Label: name}, nil
}

func (p *intParser) consumeFenvPragma() {
	switch p.tokens[p.at].Text {
	case "ON":
		p.fenvAccess = true
	case "OFF", "DEFAULT":
		p.fenvAccess = false
	case "FE_DYNAMIC":
		p.fenvRound = FenvDynamic
	case "FE_TONEAREST":
		p.fenvRound = fenvNearest
	case "FE_DOWNWARD":
		p.fenvRound = FenvDown
	case "FE_UPWARD":
		p.fenvRound = FenvUp
	case "FE_TOWARDZERO":
		p.fenvRound = FenvTowardZero
	}
	p.at++
}
