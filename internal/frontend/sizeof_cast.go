package frontend

// startsCTypeName disambiguates parenthesized type names from expressions.
// A visible typedef name may be hidden by an ordinary identifier.
func (p *intParser) startsCTypeName() bool {
	if p.peek() != "(" || p.at+1 >= len(p.tokens) {
		return false
	}
	s := p.tokens[p.at+1].Text
	if isCTypeStart(s) {
		return true
	}
	_, ok := p.typedefType(s)
	return ok
}

func (p *intParser) parenthesizedCTypeName() (CType, error) {
	if err := p.expect("("); err != nil {
		return CType{}, err
	}
	base, err := p.objectType()
	if err != nil {
		return CType{}, err
	}
	name, _, typ, err := p.declarator(base, true)
	if err != nil {
		return CType{}, err
	}
	if name != "" {
		return CType{}, p.Errorf("type name cannot declare an identifier")
	}
	if err := p.expect(")"); err != nil {
		return CType{}, err
	}
	return typ, nil
}

func (p *intParser) sizeOrAlign() (*IntExpression, error) {
	op := p.peek()
	p.at++
	boundMark := p.arrayBoundMark()
	referenceMark := len(p.internalReferences)
	var typ CType
	var operand *IntExpression
	if p.startsCTypeName() || p.startsCompoundStorage() {
		var err error
		var storage cStorage
		storage, typ, err = p.compoundTypeName()
		if err != nil {
			return nil, err
		}
		if p.peek() == "{" {
			if op != "sizeof" {
				return nil, p.Errorf("%s requires a parenthesized type name", op)
			}
			operand, err = p.compoundLiteral(typ, storage)
			if err != nil {
				return nil, err
			}
			operand, err = p.postfixTail(operand)
			if err != nil {
				return nil, err
			}
			if isCBitField(operand) {
				return nil, p.Errorf("sizeof cannot apply to a bit-field")
			}
			typ = operand.Typ
		} else if storage.kind != "" || storage.constexpr || storage.threadLocal || storage.hasAlignment {
			return nil, p.Errorf("storage or alignment specifier requires a compound literal")
		}
	} else {
		if op != "sizeof" {
			return nil, p.Errorf("%s requires a parenthesized type name", op)
		}
		var err error
		operand, err = p.unary()
		if err != nil {
			return nil, err
		}
		if isCBitField(operand) {
			return nil, p.Errorf("sizeof cannot apply to a bit-field")
		}
		typ = operand.Typ
	}
	bounds := p.takeArrayBounds(boundMark)
	if !typ.isCompleteObject() {
		return nil, p.Errorf("%s requires a complete object type", op)
	}
	if op == "sizeof" && typ.IsVLA() {
		return &IntExpression{Op: "vla_size", Typ: p.target.SizeType(), CalcType: typ, Left: operand, Bounds: bounds}, nil
	}
	p.internalReferences = p.internalReferences[:referenceMark]
	value := typ.Size()
	if op != "sizeof" {
		value = typ.Align()
	}
	return &IntExpression{Op: "literal", Typ: p.target.SizeType(), Literal: uint64(value)}, nil
}
