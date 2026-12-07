package frontend

import "fmt"

// constexprValue records the initialized leaves and active union members of
// an object whose value is fixed during translation. The object still has
// ordinary storage and retains its identity when used as an lvalue.
type constexprValue struct {
	elements []CInitElement
	unions   map[unionInitKey]int
}

func checkConstexprType(typ CType) error {
	if typ.isVariablyModified() {
		return fmt.Errorf("constexpr object cannot have variably modified type")
	}
	if typ.IsVoid() || typ.IsFunction() || !typ.isIncompleteArray() && typ.Size() == 0 {
		return fmt.Errorf("constexpr requires a complete object type or an array of unknown size")
	}
	if typ.Qualifiers()&(CRestrict|CVolatile|CAtomic) != 0 {
		return fmt.Errorf("constexpr object cannot be restrict-, volatile-, or atomic-qualified")
	}
	if typ.IsArray() {
		return checkConstexprType(*typ.Elem)
	}
	if typ.IsRecord() {
		for _, field := range typ.Record.Fields {
			if err := checkConstexprType(field.Typ); err != nil {
				return err
			}
		}
	}
	return nil
}

// constantReference recognizes a named or compound literal constant, or a
// direct member of one. Indirection and array subscripting do not qualify.
func constantReference(expr *IntExpression) (*constexprValue, initTarget, error) {
	if expr == nil {
		return nil, initTarget{}, nil
	}
	target := initTarget{typ: expr.Typ}
	if expr.constant != nil {
		return expr.constant, target, nil
	}
	if expr.Op == "object" {
		return expr.Object.constant, target, nil
	}
	if expr.Op != "member" {
		return nil, target, nil
	}
	value, base, err := constantReference(expr.Left)
	if value == nil || err != nil {
		return nil, target, err
	}
	for _, index := range base.typ.memberPath(expr.Member.Name) {
		if base.typ.Record.Union && value.activeUnionMember(base.typ.Record, base.offset) != index {
			return nil, target, fmt.Errorf("constant expression accesses inactive union member %q", expr.Member.Name)
		}
		field := &base.typ.Record.Fields[index]
		base.offset += field.Offset
		base.typ = field.Typ
		if field.BitField {
			target.field = field
		}
	}
	target.offset = base.offset
	return value, target, nil
}

func (v *constexprValue) activeUnionMember(record *CRecord, offset int) int {
	if index, ok := v.unions[unionInitKey{record, offset}]; ok {
		return index
	}
	for index, field := range record.Fields {
		if field.Name != "" || field.Anonymous {
			return index
		}
	}
	return -1
}

func constexprScalar(expr *IntExpression) (uint64, bool, error) {
	value, target, err := constantReference(expr)
	if value == nil || err != nil || expr.Typ.IsAggregate() {
		return 0, false, err
	}
	for _, element := range value.elements {
		if element.Offset == target.offset && element.Field == target.field && !element.Clear {
			return element.Expr.Literal, true, nil
		}
	}
	return 0, true, nil
}

// C23 6.7.2 also requires a real signaling NaN initializer to have
// compatible unqualified type with the corresponding real destination.
func sameConstexprValue(before, after wideArithmeticValue) bool {
	if kind, negative, ok := classifyNonfiniteFloat(before); ok {
		if kind == floatingSignalingNaN && !CompatibleCType(before.typ.Unqualified(), after.typ.Unqualified()) {
			return false
		}
		afterKind, afterNegative, afterNonfinite := classifyNonfiniteFloat(after)
		return afterNonfinite && kind == afterKind && negative == afterNegative
	}
	a, _, aerr := wideRat(before)
	b, _, berr := wideRat(after)
	return aerr == nil && berr == nil && a.Cmp(b) == 0
}

func (p *intParser) constexprScalarInitializer(typ CType, field *CMember, expr *IntExpression) (*IntExpression, error) {
	original := expr
	if typ.IsFloating() && !expr.Typ.IsInteger() && !expr.Typ.IsFloating() {
		return nil, p.Errorf("constexpr real floating initializer must have integer or real floating type")
	}
	if typ.IsInteger() && !expr.Typ.IsInteger() && expr.Typ.IsArithmetic() {
		return nil, p.Errorf("constexpr integer initializer must be an integer constant expression")
	}
	expr, err := p.coerceCValue(expr, typ)
	if err != nil {
		return nil, p.Errorf("constexpr initializer: %v", err)
	}
	if typ.IsPointer() || typ.IsNullptr() {
		addr, err := foldPointerConstant(expr)
		if err != nil || addr.immediate != 0 || addr.object != nil || addr.function != nil {
			return nil, p.Errorf("constexpr pointer initializer must be a null pointer")
		}
		return &IntExpression{Op: "literal", Typ: typ.Unqualified()}, nil
	}
	if typ.IsComplex() {
		if err := checkArithmeticConstantForm(original); err != nil {
			return nil, p.Errorf("constexpr initializer: %v", err)
		}
		source, err := foldComplexArithmetic(original)
		if err != nil {
			return nil, p.Errorf("constexpr initializer: %v", err)
		}
		v, err := convertComplexConstant(source, typ, original.fenvRound)
		if err != nil || !sameConstexprValue(source.real, v.real) || !sameConstexprValue(source.imag, v.imag) {
			return nil, p.Errorf("constexpr initializer changes value when converted to %s", typ.Name)
		}
		return &IntExpression{Op: "complex", Typ: typ.Unqualified(), Left: scalarConstantExpr(v.real), Right: scalarConstantExpr(v.imag)}, nil
	}
	target := typ
	if field != nil {
		target.Width = field.Bits
		if typ.IsBool() {
			target.Unsigned = true
		}
	}
	if typ.IsFloating() && (typ.IsLongDouble() || containsLongDouble(expr)) {
		if err := checkArithmeticConstantForm(original); err != nil {
			return nil, p.Errorf("constexpr initializer: %v", err)
		}
		v, err := foldWideArithmetic(original)
		if err != nil {
			return nil, p.Errorf("constexpr initializer: %v", err)
		}
		converted, err := convertWide(v, target, original.fenvRound)
		if err != nil || !sameConstexprValue(v, converted) {
			return nil, p.Errorf("constexpr initializer changes value when converted to %s", typ.Name)
		}
		if typ.IsLongDouble() {
			return &IntExpression{Op: "long_double", Typ: typ.Unqualified(), LongDouble: converted.bits}, nil
		}
		op := "literal"
		if typ.IsFloating() {
			op = "float"
		} else if field != nil {
			converted.bits[0] = convertIntBits(converted.bits[0], target, typ)
		}
		return &IntExpression{Op: op, Typ: typ.Unqualified(), Literal: converted.bits[0]}, nil
	}
	var bits uint64
	if typ.IsInteger() {
		if !expr.Typ.IsInteger() {
			return nil, p.Errorf("constexpr integer initializer must be an integer constant expression")
		}
		bits, err = EvaluateIntConstant(expr)
	} else {
		bits, err = EvaluateArithmeticConstant(expr)
	}
	if err != nil {
		return nil, p.Errorf("constexpr initializer: %v", err)
	}
	result, err := convertArithmeticBits(bits, expr.Typ, target, original.fenvRound)
	source := wideArithmeticValue{typ: expr.Typ, bits: [2]uint64{bits}}
	converted := wideArithmeticValue{typ: target, bits: [2]uint64{result}}
	if err != nil || !sameConstexprValue(source, converted) {
		return nil, p.Errorf("constexpr initializer changes value when converted to %s", typ.Name)
	}
	op := "literal"
	if typ.IsFloating() {
		op = "float"
	} else if field != nil {
		result = convertIntBits(result, target, typ)
	}
	return &IntExpression{Op: op, Typ: typ.Unqualified(), Literal: result}, nil
}

// copyConstantInitializer expands a record constant into relocatable scalar
// initializers, retaining omitted fields and the union's active member.
func (p *intParser) copyConstantInitializer(typ CType, offset int, expr *IntExpression, result *[]CInitElement, state *initState) error {
	if !CompatibleCType(typ.Unqualified(), expr.Typ.Unqualified()) {
		return p.Errorf("incompatible record initializer type %s for %s", expr.Typ.Name, typ.Name)
	}
	value, base, err := constantReference(expr)
	if err != nil {
		return p.Errorf("constant record initializer: %v", err)
	}
	if value == nil {
		return p.Errorf("record initializer must be a named or compound literal constant")
	}
	limit := base.offset + typ.Size()
	for _, element := range value.elements {
		if element.Offset >= base.offset && element.Offset < limit {
			element.Offset += offset - base.offset
			*result = append(*result, element)
		}
	}
	for key, index := range value.unions {
		if key.offset >= base.offset && key.offset < limit && key.record.Bytes <= limit-key.offset {
			key.offset += offset - base.offset
			state.unions[key] = index
		}
	}
	return nil
}

func (p *intParser) constexprInitializer(typ CType, expr *IntExpression) (CType, *constexprValue, error) {
	if err := checkConstexprType(typ); err != nil {
		return CType{}, nil, p.Errorf("%v", err)
	}
	typ, err := qualifyCType(typ, CConst)
	if err != nil {
		return CType{}, nil, p.Errorf("constexpr type: %v", err)
	}
	state := initState{unions: make(map[unionInitKey]int), constexpr: true}
	init := make([]CInitElement, 0)
	if expr == nil && typ.IsRecord() && p.peek() != "{" {
		expr, err = p.expression(1)
		if err != nil {
			return CType{}, nil, err
		}
	}
	switch {
	case expr == nil:
		typ, init, err = p.completeInitializer(typ, &state)
	case typ.IsRecord():
		err = p.copyConstantInitializer(typ, 0, expr, &init, &state)
	default:
		expr, err = p.constexprScalarInitializer(typ, nil, expr)
		init = append(init, CInitElement{Typ: typ, Expr: expr})
	}
	if err != nil {
		return CType{}, nil, err
	}
	return typ, &constexprValue{elements: init, unions: state.unions}, nil
}

func (p *intParser) typedConstexprDeclaration(base CType, specifiers cStorage, unit *IntTranslationUnit) ([]*IntStatement, error) {
	var result []*IntStatement
	// A constexpr declaration with a type specifier may declare several
	// objects (6.7.1p1 init-declarator-list); each needs its own initializer.
	for {
		name, pos, typ, err := p.declarator(base, false)
		if err != nil {
			return nil, err
		}
		if err := p.checkConstexprDeclaration(name, pos, specifiers.kind, unit); err != nil {
			return nil, err
		}
		if err := p.expect("="); err != nil {
			return nil, err
		}
		previous := p.initializingName
		p.initializingName = name
		typ, value, err := p.constexprInitializer(typ, nil)
		p.initializingName = previous
		if err != nil {
			return nil, err
		}
		if err := specifiers.checkAlignment(typ); err != nil {
			return nil, pos.Errorf("%v", err)
		}
		result = append(result, p.defineConstexpr(name, pos, specifiers, typ, value, unit)...)
		if p.peek() == "," {
			p.at++
			continue
		}
		if err := p.expect(";"); err != nil {
			return nil, err
		}
		return result, nil
	}
}

func (p *intParser) inferredConstexprDeclaration(name string, pos SourcePosition, typ CType, init *IntExpression, specifiers cStorage, unit *IntTranslationUnit) ([]*IntStatement, error) {
	if err := p.checkConstexprDeclaration(name, pos, specifiers.kind, unit); err != nil {
		return nil, err
	}
	typ, value, err := p.constexprInitializer(typ, init)
	if err != nil {
		return nil, err
	}
	if err := specifiers.checkAlignment(typ); err != nil {
		return nil, pos.Errorf("%v", err)
	}
	return p.defineConstexpr(name, pos, specifiers, typ, value, unit), nil
}

func (p *intParser) checkConstexprDeclaration(name string, pos SourcePosition, storage string, unit *IntTranslationUnit) error {
	if storage != "" && storage != "static" && (unit != nil || storage != "register") {
		return pos.Errorf("invalid storage class %s for a constexpr object", storage)
	}
	if unit != nil {
		_, alias := p.fileTypedefs[name]
		if alias || p.enumAtScope(0, name) != nil || p.linkedObjects[name] != nil || p.linkedFunctions[name] != nil {
			return pos.Errorf("conflicting declaration of %q", name)
		}
		return nil
	}
	i := len(p.scopes) - 1
	_, local := p.scopes[i][name]
	_, alias := p.typedefs[i][name]
	if local || alias || p.linkedScopes[i][name] != nil || p.enumAtScope(len(p.tags)-1, name) != nil {
		return pos.Errorf("conflicting declaration of %q", name)
	}
	if i == 0 {
		for _, param := range p.params {
			if param.Name == name {
				return pos.Errorf("duplicate parameter %q", name)
			}
		}
	}
	return nil
}

func (p *intParser) defineConstexpr(name string, pos SourcePosition, specifiers cStorage, typ CType, value *constexprValue, unit *IntTranslationUnit) []*IntStatement {
	if unit != nil {
		obj := &IntObjectDecl{Name: name, Pos: pos, Typ: typ, Internal: true, ArrayInit: value.elements, constant: value,
			objectAlignment: specifiers.objectAlignment(), alignedDefinition: specifiers.hasAlignment}
		p.objects[name], p.linkedObjects[name] = obj, obj
		unit.Objects = append(unit.Objects, obj)
		return nil
	}
	i := len(p.scopes) - 1
	if specifiers.kind == "static" {
		obj := &IntObjectDecl{Name: fmt.Sprintf("$block.%d", len(p.blockObjects)), Pos: pos, Typ: typ, Internal: true, ArrayInit: value.elements, constant: value,
			objectAlignment: specifiers.objectAlignment(), alignedDefinition: specifiers.hasAlignment}
		p.blockObjects = append(p.blockObjects, obj)
		p.linkedScopes[i][name] = &IntExpression{Op: "object", Typ: typ, Object: obj}
		return nil
	}
	index := len(p.locals)
	p.locals = append(p.locals, IntLocal{Name: name, Typ: typ, constant: value, register: specifiers.kind == "register", Alignment: specifiers.alignment})
	p.scopes[i][name] = index
	stmt := &IntStatement{Op: "decl", Pos: pos, Local: index, Typ: typ}
	if typ.IsAggregate() {
		stmt.ArrayInit = value.elements
	} else if len(value.elements) != 0 {
		stmt.Expr = value.elements[0].Expr
	} else {
		op := "literal"
		if typ.IsLongDouble() {
			op = "long_double"
		} else if typ.IsFloating() {
			op = "float"
		}
		stmt.Expr = &IntExpression{Op: op, Typ: typ.Unqualified()}
	}
	return []*IntStatement{stmt}
}
