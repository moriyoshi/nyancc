package frontend

import "strconv"

// genericSelection resolves the selection during parsing. The controlling
// expression and unselected expressions are parsed and checked, but are not
// retained in the result, so neither can be evaluated during lowering.
func (p *intParser) genericSelection() (*IntExpression, error) {
	p.at++ // _Generic
	if err := p.expect("("); err != nil {
		return nil, err
	}
	controlMark := len(p.internalReferences)
	control, err := p.expression(1)
	if err != nil {
		return nil, err
	}
	p.internalReferences = p.internalReferences[:controlMark]
	// Lvalue conversion drops qualifiers (footnote 89); apply that to
	// non-lvalue operands too, such as a const member of a returned struct.
	controlType := p.decay(control).Typ.Unqualified()
	if err := p.expect(","); err != nil {
		return nil, err
	}
	types := make(map[string][]CType)
	var selected, fallback *IntExpression
	var fallbackReferences []internalReference
	for {
		isDefault := p.peek() == "default"
		var typ CType
		if isDefault {
			if fallback != nil {
				return nil, p.Errorf("duplicate default generic association")
			}
			p.at++
		} else {
			base, err := p.objectType()
			if err != nil {
				return nil, err
			}
			name, _, t, err := p.declarator(base, true)
			if err != nil {
				return nil, err
			}
			if name != "" {
				return nil, p.Errorf("generic association type name cannot declare an identifier")
			}
			typ = t
			if !typ.isCompleteObject() || typ.isVariablyModified() {
				return nil, p.Errorf("generic association requires a complete object type with no variable bounds")
			}
			// Only types of the same shape can be compatible, so the
			// duplicate check stays linear in the number of associations.
			shape := compatibilityShape(typ)
			for _, previous := range types[shape] {
				if CompatibleCType(previous, typ) {
					return nil, p.Errorf("generic associations have compatible types")
				}
			}
			types[shape] = append(types[shape], typ)
		}
		if err := p.expect(":"); err != nil {
			return nil, err
		}
		referenceMark := len(p.internalReferences)
		value, err := p.expression(1)
		if err != nil {
			return nil, err
		}
		if isDefault {
			fallback = value
			fallbackReferences = append(fallbackReferences, p.internalReferences[referenceMark:]...)
			p.internalReferences = p.internalReferences[:referenceMark]
		} else if CompatibleCType(controlType, typ) {
			if selected != nil {
				return nil, p.Errorf("multiple generic associations match controlling type")
			}
			selected = value
		} else {
			p.internalReferences = p.internalReferences[:referenceMark]
		}
		if p.peek() != "," {
			break
		}
		p.at++
	}
	if err := p.expect(")"); err != nil {
		return nil, err
	}
	if selected != nil {
		return selected, nil
	}
	if fallback != nil {
		p.internalReferences = append(p.internalReferences, fallbackReferences...)
		return fallback, nil
	}
	return nil, p.Errorf("no generic association matches controlling type")
}

// compatibilityShape returns a key that is equal for compatible types (it may
// also be equal for types that are not).
func compatibilityShape(t CType) string {
	if t.Enum != nil {
		t = t.Enum.baseWithQual(t.Qual)
	}
	shape := strconv.Itoa(int(t.Qualifiers()))
	switch t.Kind {
	case CPointer:
		return shape + "P(" + compatibilityShape(*t.Elem) + ")"
	case CArray:
		return shape + "A(" + compatibilityShape(*t.Elem) + ")"
	case CRecordObject:
		return shape + "R" + strconv.FormatBool(t.Record.Union) + t.Record.Tag
	case cFunction:
		return shape + "F" + strconv.Itoa(len(t.Function.Params)) + strconv.FormatBool(t.Function.Variadic) + "(" + compatibilityShape(t.Function.Result) + ")"
	}
	return shape + "S" + t.Unqualified().Name
}
