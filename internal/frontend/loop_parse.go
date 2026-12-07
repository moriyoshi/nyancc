package frontend

// forStatement keeps the declaration scope alive through all three clauses
// and the body, then removes it before parsing the following statement.
func (p *intParser) forStatement(pos SourcePosition, scopeOnly bool) (*IntStatement, error) {
	p.at++
	if err := p.expect("("); err != nil {
		return nil, err
	}
	popScope := p.pushBlockScope()
	defer popScope()
	s := &IntStatement{Op: "for", Pos: pos, ScopeOnly: scopeOnly}
	if p.startsDeclaration() {
		// N3220 6.8.6 has no storage-class restriction on clause-1 (the C17
		// constraint was removed in C23).
		var err error
		s.Statements, err = p.declaration()
		if err != nil {
			return nil, err
		}
	} else if p.peek() == ";" {
		p.at++
	} else {
		initPos := p.Position()
		init, err := p.fullExpression()
		if err != nil {
			return nil, err
		}
		if err = p.expect(";"); err != nil {
			return nil, err
		}
		p.discardCheck(init, initPos)
		s.Statements = []*IntStatement{{Op: "expr", Pos: initPos, Expr: init}}
	}
	for _, init := range s.Statements {
		init.FenvAccess = p.fenvAccess
		init.FenvRound = p.fenvRound
	}
	if p.peek() != ";" {
		var err error
		s.Expr, err = p.fullExpression()
		if err != nil {
			return nil, err
		}
		s.Expr = p.decay(s.Expr)
		if !scalarCValue(s.Expr) {
			return nil, p.Errorf("for condition must have scalar type")
		}
	}
	if err := p.expect(";"); err != nil {
		return nil, err
	}
	if p.peek() != ")" {
		var err error
		updatePos := p.Position()
		s.Update, err = p.fullExpression()
		if err != nil {
			return nil, err
		}
		p.discardCheck(s.Update, updatePos)
	}
	if err := p.expect(")"); err != nil {
		return nil, err
	}
	// A scope-only for is not a target of break and continue: they keep
	// referring to the loop or switch around it.
	if !scopeOnly {
		p.loopDepth++
	}
	var err error
	s.ThenBranch, err = p.secondaryBlock()
	if !scopeOnly {
		p.loopDepth--
	}
	if err != nil {
		return nil, err
	}
	return s, nil
}

func (p *intParser) doStatement(pos SourcePosition) (*IntStatement, error) {
	popScope := p.pushBlockScope()
	defer popScope()
	p.at++
	p.loopDepth++
	body, err := p.secondaryBlock()
	p.loopDepth--
	if err != nil {
		return nil, err
	}
	if err := p.expect("while"); err != nil {
		return nil, err
	}
	if err := p.expect("("); err != nil {
		return nil, err
	}
	cond, err := p.fullExpression()
	if err != nil {
		return nil, err
	}
	cond = p.decay(cond)
	if !scalarCValue(cond) {
		return nil, p.Errorf("do condition must have scalar type")
	}
	if err := p.expect(")"); err != nil {
		return nil, err
	}
	if err := p.expect(";"); err != nil {
		return nil, err
	}
	return &IntStatement{Op: "do", Pos: pos, Expr: cond, ThenBranch: body}, nil
}
