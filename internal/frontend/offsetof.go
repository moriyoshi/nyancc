package frontend

// offsetofExpr implements the standard-header macro for complete record
// types, including constant indices into array members.
func (p *intParser) offsetofExpr() (*IntExpression, error) {
	pos := p.Position()
	p.at++
	if err := p.expect("("); err != nil {
		return nil, err
	}
	base, err := p.objectType()
	if err != nil {
		return nil, err
	}
	name, _, typ, err := p.declarator(base, true)
	if err != nil {
		return nil, err
	}
	if name != "" || !typ.IsRecord() || typ.Size() == 0 {
		return nil, pos.Errorf("offsetof requires a complete structure or union type")
	}
	if err := p.expect(","); err != nil {
		return nil, err
	}
	offset := 0
	for {
		memberName, err := p.identifier()
		if err != nil {
			return nil, err
		}
		member, ok := typ.member(memberName)
		if !ok {
			return nil, pos.Errorf("unknown member %q in offsetof", memberName)
		}
		if member.BitField {
			return nil, pos.Errorf("offsetof cannot designate a bit-field")
		}
		bound := member.Typ.Count
		if member.Flexible {
			// offsetof uses a static object of the given type. Its trailing
			// padding can hold elements of the flexible member. Even without
			// room for an element, its first address may be formed (6.7.3.2).
			bound = max(1, (typ.Size()-member.Offset)/member.Typ.Elem.Size())
		}
		offset += member.Offset
		typ = member.Typ
		for p.peek() == "[" {
			p.at++
			if !typ.IsArray() {
				return nil, pos.Errorf("offsetof subscript requires an array member")
			}
			index, err := p.fullExpression()
			if err != nil {
				return nil, err
			}
			bits, err := EvaluateIntConstant(index)
			if err != nil {
				return nil, pos.Errorf("offsetof subscript: %v", err)
			}
			i := exactIntValue(bits, index.Typ)
			if i.Sign() < 0 || !i.IsInt64() || i.Int64() >= int64(bound) {
				return nil, pos.Errorf("offsetof subscript outside the array")
			}
			if err := p.expect("]"); err != nil {
				return nil, err
			}
			typ = *typ.Elem
			offset += int(i.Int64()) * typ.Size()
			bound = typ.Count
		}
		if p.peek() != "." {
			break
		}
		p.at++
	}
	if err := p.expect(")"); err != nil {
		return nil, err
	}
	return &IntExpression{Op: "literal", Typ: p.target.SizeType(), Literal: uint64(offset)}, nil
}
