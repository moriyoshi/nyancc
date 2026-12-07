package frontend

func (p *intParser) typeofSpecifier() (CType, error) {
	unqual := p.peek() == "typeof_unqual"
	p.at++
	referenceMark := len(p.internalReferences)
	var typ CType
	if p.startsCTypeName() {
		var err error
		typ, err = p.parenthesizedCTypeName()
		if err != nil {
			return CType{}, err
		}
	} else {
		if err := p.expect("("); err != nil {
			return CType{}, err
		}
		operand, err := p.fullExpression()
		if err != nil {
			return CType{}, err
		}
		if err := p.expect(")"); err != nil {
			return CType{}, err
		}
		if isCBitField(operand) {
			return CType{}, p.Errorf("typeof cannot apply to a bit-field")
		}
		typ = operand.Typ
		if typ.isVariablyModified() {
			p.pendingArrayBounds = append(p.pendingArrayBounds, &CArrayBound{Expr: operand, Discard: true})
		}
	}
	if unqual {
		typ = typ.Unqualified()
	}
	if !typ.isVariablyModified() {
		p.internalReferences = p.internalReferences[:referenceMark]
	}
	return typ, nil
}
