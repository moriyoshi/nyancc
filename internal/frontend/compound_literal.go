package frontend

import "fmt"

// Storage-class specifiers in compound literals precede the type name.
func (p *intParser) startsCompoundStorage() bool {
	if p.peek() != "(" || p.at+1 >= len(p.tokens) {
		return false
	}
	switch p.tokens[p.at+1].Text {
	case "static", "constexpr", "thread_local", "_Thread_local", "register", "alignas", "_Alignas":
		return true
	}
	return false
}

func (p *intParser) compoundTypeName() (cStorage, CType, error) {
	p.at++ // (
	var storage cStorage
storageSpecifiers:
	for {
		switch s := p.peek(); s {
		case "static", "register":
			if storage.kind != "" {
				return cStorage{}, CType{}, p.Errorf("multiple compound literal storage classes")
			}
			storage.kind = s
		case "constexpr":
			if storage.constexpr {
				return cStorage{}, CType{}, p.Errorf("duplicate constexpr specifier")
			}
			storage.constexpr = true
		case "thread_local", "_Thread_local":
			if storage.threadLocal {
				return cStorage{}, CType{}, p.Errorf("duplicate thread_local specifier")
			}
			storage.threadLocal = true
		default:
			break storageSpecifiers
		}
		p.at++
	}
	if storage.kind == "register" && len(p.scopes) == 0 && p.prototypeDepth == 0 {
		return cStorage{}, CType{}, p.Errorf("file-scope compound literal cannot have register storage")
	}
	if storage.threadLocal {
		if storage.constexpr || storage.kind == "register" {
			return cStorage{}, CType{}, p.Errorf("invalid storage classes for a thread-local compound literal")
		}
		if (len(p.scopes) != 0 || p.prototypeDepth != 0) && storage.kind != "static" {
			return cStorage{}, CType{}, p.Errorf("block-scope thread-local compound literal requires static")
		}
	}
	var typeSpecifiers cStorage
	base, err := p.typeSpecifiers(&typeSpecifiers, true)
	if err != nil {
		return cStorage{}, CType{}, err
	}
	if typeSpecifiers.inline || typeSpecifiers.noReturnSpecifier {
		return cStorage{}, CType{}, p.Errorf("function specifier requires a function declaration")
	}
	if typeSpecifiers.kind != "" || typeSpecifiers.constexpr || typeSpecifiers.threadLocal {
		return cStorage{}, CType{}, p.Errorf("storage specifiers must precede a compound literal's type name")
	}
	storage.alignment = typeSpecifiers.alignment
	storage.hasAlignment = typeSpecifiers.hasAlignment
	name, _, typ, err := p.declarator(base, true)
	if err != nil {
		return cStorage{}, CType{}, err
	}
	if name != "" {
		return cStorage{}, CType{}, p.Errorf("type name cannot declare an identifier")
	}
	if err := p.expect(")"); err != nil {
		return cStorage{}, CType{}, err
	}
	return storage, typ, nil
}

func (p *intParser) compoundLiteral(typ CType, storage cStorage) (*IntExpression, error) {
	pos := p.Position()
	if err := storage.checkAlignment(typ); err != nil {
		return nil, pos.Errorf("%v", err)
	}
	if typ.IsArray() && (typ.IsVLA() || typ.Elem.IsVLA()) {
		return nil, p.Errorf("compound literal cannot have variable length array type")
	}
	if typ.IsVoid() || typ.IsFunction() || (!typ.isIncompleteArray() && typ.Size() == 0) {
		return nil, p.Errorf("compound literal requires a complete object type or an array of unknown size")
	}
	if len(p.scopes) == 0 && p.prototypeDepth == 0 && typ.isVariablyModified() {
		return nil, pos.Errorf("variably modified compound literal requires block or function prototype scope")
	}
	var value *constexprValue
	var init []CInitElement
	var err error
	static := storage.kind == "static" || storage.threadLocal || len(p.scopes) == 0 && p.prototypeDepth == 0
	if static && !storage.constexpr {
		p.auditInlineStatic(typ, pos)
	}
	if storage.constexpr {
		typ, value, err = p.constexprInitializer(typ, nil)
		if err == nil {
			init = value.elements
		}
	} else {
		state := initState{unions: make(map[unionInitKey]int), static: static}
		typ, init, err = p.completeInitializer(typ, &state)
	}
	if err != nil {
		return nil, err
	}
	if typ.Size() <= 0 {
		return nil, p.Errorf("compound literal requires a complete object type")
	}
	// A prototype determines the type without creating an object. Keep
	// the descriptor in case this parameter list belongs to a definition.
	if p.prototypeDepth > 0 {
		if static {
			for _, elem := range init {
				if elem.Clear {
					continue
				}
				if _, err := foldStaticInitializer(elem.Typ, elem.Expr); err != nil {
					return nil, pos.Errorf("static compound literal initializer: %v", err)
				}
			}
			// Keep its address category for checking another initializer.
			// This descriptor is not added to the translation unit's objects.
			return &IntExpression{Op: "object", Typ: typ, Object: &IntObjectDecl{Pos: pos, Typ: typ, Internal: true, ThreadLocal: storage.threadLocal, ArrayInit: init, constant: value,
				objectAlignment: storage.objectAlignment(), alignedDefinition: storage.hasAlignment}}, nil
		}
		return &IntExpression{Op: "compound_literal", Typ: typ, Local: -1, CompoundInit: init, constant: value, register: storage.kind == "register", alignment: storage.alignment}, nil
	}
	if static {
		obj := &IntObjectDecl{Name: fmt.Sprintf("$compound.%d", len(p.compoundObjects)), Pos: pos, Typ: typ, Internal: true, ThreadLocal: storage.threadLocal, ArrayInit: init, constant: value,
			objectAlignment: storage.objectAlignment(), alignedDefinition: storage.hasAlignment}
		p.compoundObjects = append(p.compoundObjects, obj)
		return &IntExpression{Op: "object", Typ: typ, Object: obj}, nil
	}
	local := len(p.locals)
	p.locals = append(p.locals, IntLocal{Typ: typ, Addressable: true, Alignment: storage.alignment})
	return &IntExpression{Op: "compound_literal", Typ: typ, Local: local, CompoundInit: init, constant: value, register: storage.kind == "register"}, nil
}

// Parameter bounds of a definition can evaluate compound literals. Their
// storage must exist before entering the function body.
func (p *intParser) bindParameterCompoundLiterals(params []IntParameter) {
	var visit func(*IntExpression)
	visit = func(e *IntExpression) {
		if e == nil {
			return
		}
		if e.Op == "compound_literal" && e.Local < 0 {
			e.Local = len(p.locals)
			p.locals = append(p.locals, IntLocal{Typ: e.Typ, Addressable: true, Alignment: e.alignment})
		}
		if e.Op == "object" && e.Object.Name == "" {
			e.Object.Name = fmt.Sprintf("$compound.%d", len(p.compoundObjects))
			p.compoundObjects = append(p.compoundObjects, e.Object)
			for _, element := range e.Object.ArrayInit {
				visit(element.Expr)
			}
		}
		for _, bound := range e.Bounds {
			visit(bound.Expr)
		}
		for _, child := range []*IntExpression{e.Left, e.Right, e.Otherwise} {
			visit(child)
		}
		for _, arg := range e.Arguments {
			visit(arg)
		}
		for _, element := range e.CompoundInit {
			visit(element.Expr)
		}
	}
	for _, param := range params {
		for _, bound := range param.Bounds {
			visit(bound.Expr)
		}
	}
}

// The parser checks each compound literal, including literals in expressions
// discarded by sizeof, typeof, or generic selection. Only objects still
// referenced by the translation unit need storage and relocations.
func appendReferencedCompoundObjects(unit *IntTranslationUnit, objects []*IntObjectDecl) {
	if len(objects) == 0 {
		return
	}
	unreferenced := make(map[*IntObjectDecl]bool, len(objects))
	for _, obj := range objects {
		unreferenced[obj] = true
	}
	var mark func(*IntExpression)
	mark = func(expr *IntExpression) {
		if expr.Op != "object" || !unreferenced[expr.Object] {
			return
		}
		delete(unreferenced, expr.Object)
		walkObjectExpressions(expr.Object, mark)
	}
	WalkUnitExpressions(unit, mark)
	for _, obj := range objects {
		if !unreferenced[obj] {
			unit.Objects = append(unit.Objects, obj)
		}
	}
}
