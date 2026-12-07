package frontend

// Each function has one implicit const char array of static storage duration.
// Materialize it only when the generated program uses its value or address.
func (p *intParser) predefinedFunctionName(pos SourcePosition) (*IntExpression, error) {
	if p.functionNameObject == nil {
		name := p.currentFunctionName
		plainChar := TargetPlainChar(p.target)
		elem := plainChar
		elem.Qual |= CConst
		typ, err := ArrayOf(elem, len(name)+1)
		if err != nil {
			return nil, pos.Errorf("__func__: %v", err)
		}
		init := make([]CInitElement, len(name))
		for i := range init {
			init[i] = CInitElement{Offset: i, Typ: elem, Expr: &IntExpression{Op: "literal", Typ: plainChar, Literal: uint64(name[i])}}
		}
		p.functionNameObject = &IntObjectDecl{
			Name: "$funcname." + name, Pos: pos, Typ: typ, Internal: true,
			ArrayInit: init, functionNameObject: true,
		}
	}
	obj := p.functionNameObject
	return &IntExpression{Op: "object", Typ: obj.Typ, Object: obj}, nil
}
