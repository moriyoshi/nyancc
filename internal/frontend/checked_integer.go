package frontend

func checkedIntegerType(typ CType) bool {
	return typ.IsInteger() && typ.Name != targetChar.Name && !typ.IsBool() && !typ.BitPrecise && typ.Enum == nil
}

func (p *intParser) checkedIntegerBuiltin(op string) (*IntExpression, error) {
	pos := p.Position()
	p.at++
	if err := p.expect("("); err != nil {
		return nil, err
	}
	destination, err := p.expression(1)
	if err != nil {
		return nil, err
	}
	destination = p.decay(destination)
	if !destination.Typ.IsPointer() || !checkedIntegerType(*destination.Typ.Elem) || !destination.Typ.Elem.isModifiable() {
		return nil, pos.Errorf("checked arithmetic requires a pointer to a modifiable standard integer object other than char or bool")
	}
	var operands [2]*IntExpression
	for i := range operands {
		if err := p.expect(","); err != nil {
			return nil, err
		}
		operand, err := p.expression(1)
		if err != nil {
			return nil, err
		}
		operands[i] = p.decay(operand)
		if !checkedIntegerType(operands[i].Typ) {
			return nil, pos.Errorf("checked arithmetic operand %d requires a standard integer type other than char or bool", i+1)
		}
	}
	if err := p.expect(")"); err != nil {
		return nil, err
	}
	return &IntExpression{Op: "checked_integer", Operation: op, Typ: TargetBool,
		Left: destination, Right: operands[0], Otherwise: operands[1]}, nil
}
