package frontend

// startsAutoInference recognizes declaration specifiers containing auto but no
// type specifier. Explicitly typed auto declarations take the ordinary path.
func (p *intParser) startsAutoInference() bool {
	i := p.at
	seen := false
	for i < len(p.tokens) {
		s := p.tokens[i].Text
		if typeQualifier(s) != 0 {
			if s == "_Atomic" && i+1 < len(p.tokens) && p.tokens[i+1].Text == "(" {
				return false // _Atomic(type) is a type specifier.
			}
			i++
			continue
		}
		switch s {
		case "auto":
			seen = true
		case "[":
			lookahead := *p
			lookahead.at = i
			if !lookahead.startsAttribute() {
				return seen
			}
			if _, err := lookahead.attributeSpecifiers(); err != nil {
				return seen
			}
			i = lookahead.at - 1
		case "alignas", "_Alignas":
			if i+1 == len(p.tokens) || p.tokens[i+1].Text != "(" {
				return seen
			}
			depth := 1
			for i += 2; i < len(p.tokens); i++ {
				switch p.tokens[i].Text {
				case "(":
					depth++
				case ")":
					depth--
				}
				if depth == 0 {
					break
				}
			}
		case "static", "extern", "register", "typedef", "thread_local", "_Thread_local", "constexpr":
		default:
			if !seen {
				return false
			}
			if isCTypeStart(s) {
				return false
			}
			if _, ok := p.typedefType(s); ok && i+1 < len(p.tokens) {
				// The new declarator can shadow a typedef in an outer scope.
				// Its attributes, if any, occur before the initializer.
				lookahead := *p
				lookahead.at = i + 1
				if _, err := lookahead.attributeSpecifiers(); err != nil {
					return true // Let the declarator parser diagnose the attributes.
				}
				return lookahead.peek() == "=" || lookahead.peek() == ")"
			}
			return true
		}
		i++
	}
	return seen
}

// inferredSpecifiers parses the declaration specifiers of an inferred declaration.
func (p *intParser) inferredSpecifiers() (CQualifier, cStorage, error) {
	var q CQualifier
	var storage cStorage
	seenAuto := false
	for {
		if p.startsAttribute() {
			attrs, err := p.attributeSpecifiers()
			if err == nil {
				err = validateAttributes(attrs, attributePointer)
			}
			if err != nil {
				return 0, cStorage{}, err
			}
			continue
		}
		s := p.peek()
		if qualifier := typeQualifier(s); qualifier != 0 {
			q |= qualifier
			p.at++
			continue
		}
		switch s {
		case "auto":
			if seenAuto {
				return 0, cStorage{}, p.Errorf("duplicate auto specifier")
			}
			seenAuto = true
		case "alignas", "_Alignas":
			align, err := p.alignmentSpecifier()
			if err != nil {
				return 0, cStorage{}, err
			}
			storage.alignment = max(storage.alignment, align)
			storage.hasAlignment = true
			continue
		case "static", "extern", "register":
			if storage.kind != "" {
				return 0, cStorage{}, p.Errorf("multiple storage classes")
			}
			storage.kind = s
		case "constexpr":
			if storage.constexpr {
				return 0, cStorage{}, p.Errorf("duplicate constexpr specifier")
			}
			storage.constexpr = true
		case "thread_local", "_Thread_local":
			if storage.threadLocal {
				return 0, cStorage{}, p.Errorf("duplicate thread_local specifier")
			}
			storage.threadLocal = true
		case "typedef":
			return 0, cStorage{}, p.Errorf("unsupported storage class in inferred declaration")
		default:
			return q, storage, p.checkInferredStorage(storage)
		}
		p.at++
	}
}

func (p *intParser) checkInferredStorage(storage cStorage) error {
	if storage.threadLocal && (storage.constexpr || storage.kind == "register") {
		return p.Errorf("invalid storage class with thread_local")
	}
	return nil
}

// inferredDeclarator parses one direct declarator and its assignment
// expression, leaving the following "," or ";" for the caller.
func (p *intParser) inferredDeclarator(q CQualifier, storage cStorage) (string, SourcePosition, CType, *IntExpression, cStorage, error) {
	pos := p.Position()
	parens := 0
	for p.peek() == "(" {
		p.at++
		parens++
	}
	name, err := p.identifier()
	if err != nil {
		return "", pos, CType{}, nil, cStorage{}, err
	}
	attrs, err := p.attributeSpecifiers()
	if err != nil {
		return "", pos, CType{}, nil, cStorage{}, err
	}
	p.autoDeclCleanups = nil
	if p.autoCleanupOK {
		p.autoDeclCleanups, attrs = splitCleanup(attrs)
	}
	if err := validateAttributes(attrs, attributeDeclaration); err != nil {
		return "", pos, CType{}, nil, cStorage{}, err
	}
	for ; parens > 0; parens-- {
		if err := p.expect(")"); err != nil {
			return "", pos, CType{}, nil, cStorage{}, err
		}
	}
	if err := p.expect("="); err != nil {
		return "", pos, CType{}, nil, cStorage{}, err
	}
	previous := p.initializingName
	p.initializingName = name
	init, err := p.expression(1)
	p.initializingName = previous
	if err != nil {
		return "", pos, CType{}, nil, cStorage{}, err
	}
	init = p.decay(init)
	typ, err := qualifyCType(init.Typ, q)
	if err != nil {
		return "", pos, CType{}, nil, cStorage{}, pos.Errorf("inferred type: %v", err)
	}
	if typ.IsVoid() || typ.Size() == 0 {
		return "", pos, CType{}, nil, cStorage{}, pos.Errorf("invalid inferred object type %s", typ.Name)
	}
	if err := storage.checkAlignment(typ); err != nil {
		return "", pos, CType{}, nil, cStorage{}, pos.Errorf("%v", err)
	}
	return name, pos, typ, init, storage, nil
}

// autoLocalDeclaration parses an inferred declaration whose init-declarators
// are each of the form identifier = assignment-expression (6.7.10p2). Each
// declarator has its own inferred type.
func (p *intParser) autoLocalDeclaration() ([]*IntStatement, error) {
	p.autoCleanupOK = true
	defer func() { p.autoCleanupOK = false }()
	q, storage, err := p.inferredSpecifiers()
	if err != nil {
		return nil, err
	}
	var all []*IntStatement
	for {
		name, pos, typ, init, specifiers, err := p.inferredDeclarator(q, storage)
		if err != nil {
			return nil, err
		}
		stmts, err := p.autoLocalOne(name, pos, typ, init, specifiers)
		if err != nil {
			return nil, err
		}
		all = append(all, stmts...)
		if p.peek() != "," {
			break
		}
		p.at++
	}
	if err := p.expect(";"); err != nil {
		return nil, err
	}
	return all, nil
}

func (p *intParser) autoLocalOne(name string, pos SourcePosition, typ CType, init *IntExpression, specifiers cStorage) ([]*IntStatement, error) {
	cleanups := append(append([]cAttribute(nil), p.autoCleanups...), p.autoDeclCleanups...)
	p.autoDeclCleanups = nil
	if err := p.checkCleanupSite(cleanups, name, specifiers.kind, specifiers, typ, false); err != nil {
		return nil, err
	}
	if specifiers.constexpr {
		return p.inferredConstexprDeclaration(name, pos, typ, init, specifiers, nil)
	}
	storage := specifiers.kind
	if specifiers.threadLocal && storage != "static" && storage != "extern" {
		return nil, pos.Errorf("block thread_local requires static or extern object")
	}
	if storage == "extern" {
		return nil, pos.Errorf("block extern declaration cannot have an initializer")
	}
	i := len(p.scopes) - 1
	if p.enumAtScope(len(p.tags)-1, name) != nil {
		return nil, pos.Errorf("conflicting declaration of %q", name)
	}
	if _, ok := p.typedefs[i][name]; ok {
		return nil, pos.Errorf("conflicting declaration of %q", name)
	}
	if _, ok := p.scopes[i][name]; ok {
		return nil, pos.Errorf("duplicate local %q", name)
	}
	if _, ok := p.linkedScopes[i][name]; ok {
		return nil, pos.Errorf("duplicate local %q", name)
	}
	if i == 0 {
		for _, param := range p.params {
			if param.Name == name {
				return nil, pos.Errorf("duplicate parameter %q", name)
			}
		}
	}
	if storage == "static" {
		if err := p.autoStaticObject(name, pos, typ, init, specifiers); err != nil {
			return nil, err
		}
		p.registerVMIdentifier(name, typ)
		return nil, nil
	}
	index := len(p.locals)
	p.locals = append(p.locals, IntLocal{Name: name, Typ: typ, register: storage == "register", Alignment: specifiers.alignment})
	p.scopes[i][name] = index
	p.registerVMIdentifier(name, typ)
	result := []*IntStatement{{Op: "decl", Pos: pos, Local: index, Typ: typ, Expr: init}}
	cleanup, err := p.cleanupStatement(cleanups, index, name, pos)
	if err != nil {
		return nil, err
	}
	if cleanup != nil {
		result = append(result, cleanup)
	}
	return result, nil
}

func (p *intParser) autoFileDeclaration(unit *IntTranslationUnit) error {
	q, storage, err := p.inferredSpecifiers()
	if err != nil {
		return err
	}
	for {
		name, pos, typ, init, specifiers, err := p.inferredDeclarator(q, storage)
		if err != nil {
			return err
		}
		if err := p.autoFileOne(unit, name, pos, typ, init, specifiers); err != nil {
			return err
		}
		if p.peek() != "," {
			break
		}
		p.at++
	}
	return p.expect(";")
}

func (p *intParser) autoFileOne(unit *IntTranslationUnit, name string, pos SourcePosition, typ CType, init *IntExpression, specifiers cStorage) error {
	if typ.isVariablyModified() {
		return pos.Errorf("variably modified identifier requires block scope and no linkage")
	}
	if specifiers.constexpr {
		_, err := p.inferredConstexprDeclaration(name, pos, typ, init, specifiers, unit)
		return err
	}
	storage := specifiers.kind
	if storage == "register" {
		return pos.Errorf("file-scope object cannot have register storage")
	}
	if _, ok := p.fileTypedefs[name]; ok {
		return pos.Errorf("conflicting declaration of %q", name)
	}
	if p.enumAtScope(0, name) != nil {
		return pos.Errorf("conflicting declaration of %q", name)
	}
	if _, ok := p.linkedFunctions[name]; ok {
		return pos.Errorf("conflicting declaration of %q", name)
	}
	obj, exists := p.linkedObjects[name]
	if exists {
		if obj.ThreadLocal != specifiers.threadLocal {
			return pos.Errorf("conflicting thread_local declaration of %q", name)
		}
		if !CompatibleCType(obj.Typ, typ) {
			return pos.Errorf("conflicting declaration of %q", name)
		}
		if (storage == "static" && !obj.Internal) || (storage == "" && obj.Internal) {
			return pos.Errorf("conflicting linkage of %q", name)
		}
		if obj.Initializer != nil || obj.ArrayInit != nil {
			return pos.Errorf("duplicate definition of %q", name)
		}
		if p.objects[name] != nil {
			typ = compositeCType(obj.Typ, typ)
		}
		obj.Typ = typ
	} else {
		obj = &IntObjectDecl{Name: name, Pos: pos, Typ: typ, Internal: storage == "static", ThreadLocal: specifiers.threadLocal}
		p.linkedObjects[name] = obj
		unit.Objects = append(unit.Objects, obj)
	}
	p.objects[name] = obj
	if err := obj.objectAlignment.merge(specifiers.objectAlignment()); err != nil {
		return pos.Errorf("%q: %v", name, err)
	}
	obj.tentative = false
	obj.alignedDefinition = specifiers.hasAlignment
	return p.staticExpressionInitializer(obj, init)
}
