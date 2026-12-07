package frontend

// attributeDeclaration is called only for an attribute-specifier-sequence
// followed by a semicolon in a block.
func (p *intParser) attributeDeclaration(attrs []cAttribute) ([]*IntStatement, error) {
	if err := validateAttributes(attrs, attributeFallthrough); err != nil {
		return nil, err
	}
	pos := p.Position()
	if err := p.expect(";"); err != nil {
		return nil, err
	}
	op := "empty"
	for _, a := range attrs {
		if a.name == "fallthrough" {
			if len(p.switchLabels) == 0 {
				return nil, a.pos.Errorf("fallthrough outside switch")
			}
			pos, op = a.pos, "fallthrough"
		}
	}
	return []*IntStatement{{Op: op, Pos: pos}}, nil
}

// A successor is propagated through blocks and selection statements. Loops
// are barriers: leaving a loop cannot reach a label in the same iteration.
func validateSwitchFallthrough(s, next *IntStatement) error {
	if s == nil {
		return nil
	}
	switch s.Op {
	case "fallthrough":
		if next == nil || (next.Op != "case" && next.Op != "default") {
			return s.Pos.Errorf("fallthrough must be followed by a switch label")
		}
	case "block":
		for i := len(s.Statements) - 1; i >= 0; i-- {
			child := s.Statements[i]
			if err := validateSwitchFallthrough(child, next); err != nil {
				return err
			}
			next = child
		}
	case "switch":
		// A nested switch is checked separately and its labels belong to it.
		return nil
	case "for", "while", "do":
		for _, init := range s.Statements {
			if err := validateSwitchFallthrough(init, nil); err != nil {
				return err
			}
		}
		return validateSwitchFallthrough(s.ThenBranch, nil)
	default:
		if err := validateSwitchFallthrough(s.ThenBranch, next); err != nil {
			return err
		}
		if err := validateSwitchFallthrough(s.ElseBranch, next); err != nil {
			return err
		}
	}
	return nil
}

func (p *intParser) startsAttributedLabel() bool {
	if !p.startsAttribute() {
		return false
	}
	save := p.at
	_, err := p.attributeSpecifiers()
	yes := err == nil && (p.peek() == "case" || p.peek() == "default" || p.startsNamedLabel())
	p.at = save
	return yes
}

func (p *intParser) attributedLabel() (*IntStatement, error) {
	attrs, err := p.attributeSpecifiers()
	if err != nil {
		return nil, err
	}
	if err := validateAttributes(attrs, attributeLabel); err != nil {
		return nil, err
	}
	if p.startsNamedLabel() {
		return p.namedLabel()
	}
	return p.currentSwitchLabel()
}
