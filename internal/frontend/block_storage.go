package frontend

import "fmt"

// bindBlockDeclaration records linked names in the lexical scope while keeping
// their linker symbols separate from the file-scope identifier namespace.
func (p *intParser) bindBlockDeclaration(name string, pos SourcePosition, typ CType, specifiers cStorage, noreturn bool) error {
	storage := specifiers.kind
	scope := p.linkedScopes[len(p.linkedScopes)-1]
	if storage == "extern" && p.peek() == "=" {
		return pos.Errorf("block-scope extern declaration cannot have an initializer")
	}
	if old, ok := scope[name]; ok {
		if storage == "static" || old.Object != nil && old.Object != p.linkedObjects[name] || !CompatibleCType(old.Typ, typ) {
			return pos.Errorf("conflicting declaration of %q", name)
		}
		if old.Object != nil {
			if old.Object.ThreadLocal != specifiers.threadLocal {
				return pos.Errorf("conflicting thread_local declaration of %q", name)
			}
			if err := old.Object.objectAlignment.merge(specifiers.objectAlignment()); err != nil {
				return pos.Errorf("%q: %v", name, err)
			}
		}
		if old.Callee != nil && specifiers.inline {
			old.Callee.inlineSpecified = true
		}
		if old.Callee != nil && noreturn && !old.Callee.Noreturn {
			return pos.Errorf("first declaration of %q must specify noreturn", name)
		}
		binding := *old
		binding.Typ = compositeCType(old.Typ, typ)
		scope[name] = &binding
		return nil
	}
	if storage != "static" {
		if prior, ok := p.visibleLinkedType(name); ok {
			if !CompatibleCType(prior, typ) {
				return pos.Errorf("conflicting declaration of %q", name)
			}
			typ = compositeCType(prior, typ)
		}
	}
	if typ.IsFunction() {
		if storage == "static" {
			return pos.Errorf("block-scope function cannot be static")
		}
		if p.linkedObjects[name] != nil {
			return pos.Errorf("conflicting declaration of %q", name)
		}
		decl := p.linkedFunctions[name]
		if decl != nil {
			if noreturn && !decl.Noreturn {
				return pos.Errorf("first declaration of %q must specify noreturn", name)
			}
			if !CompatibleCType(DeclarationFunctionType(decl), typ) {
				return pos.Errorf("conflicting declaration of %q", name)
			}
		} else {
			decl = &IntFunctionDecl{Name: name, Pos: pos, Result: typ.Function.Result, Variadic: typ.Function.Variadic, Noreturn: noreturn}
			for _, param := range typ.Function.Params {
				decl.Params = append(decl.Params, param.Typ)
			}
			p.linkedFunctions[name] = decl
			p.blockFunctions = append(p.blockFunctions, decl)
		}
		decl.inlineSpecified = decl.inlineSpecified || specifiers.inline
		scope[name] = &IntExpression{Op: "function", Typ: typ, Callee: decl}
		return nil
	}
	if typ.IsVoid() {
		return pos.Errorf("object cannot have void type")
	}
	if storage == "static" {
		p.auditInlineStatic(typ, pos)
		if typ.Size() == 0 && !(typ.isIncompleteArray() && p.peek() == "=") {
			return pos.Errorf("static object has incomplete type")
		}
		obj := &IntObjectDecl{Name: fmt.Sprintf("$block.%d", len(p.blockObjects)), Pos: pos, Typ: typ, Internal: true, tentative: true, ThreadLocal: specifiers.threadLocal,
			objectAlignment: specifiers.objectAlignment(), alignedDefinition: specifiers.hasAlignment}
		p.blockObjects = append(p.blockObjects, obj)
		scope[name] = &IntExpression{Op: "object", Typ: typ, Object: obj}
		if p.peek() == "=" {
			p.at++
			if err := p.staticObjectInitializer(obj); err != nil {
				return err
			}
			scope[name].Typ = obj.Typ
			obj.tentative = false
		}
		return nil
	}
	if p.linkedFunctions[name] != nil {
		return pos.Errorf("conflicting declaration of %q", name)
	}
	obj := p.linkedObjects[name]
	if obj != nil {
		if obj.ThreadLocal != specifiers.threadLocal {
			return pos.Errorf("conflicting thread_local declaration of %q", name)
		}
		if !CompatibleCType(obj.Typ, typ) {
			return pos.Errorf("conflicting declaration of %q", name)
		}
	} else {
		obj = &IntObjectDecl{Name: name, Pos: pos, Typ: typ, ThreadLocal: specifiers.threadLocal}
		p.linkedObjects[name] = obj
		p.blockObjects = append(p.blockObjects, obj)
	}
	if err := obj.objectAlignment.merge(specifiers.objectAlignment()); err != nil {
		return pos.Errorf("%q: %v", name, err)
	}
	scope[name] = &IntExpression{Op: "object", Typ: typ, Object: obj}
	return nil
}

// The composite type for a block declaration only takes information from a
// prior declaration that is visible in the block. The linkage table can also
// contain declarations hidden by ordinary identifiers or in other scopes.
func (p *intParser) visibleLinkedType(name string) (CType, bool) {
	for i := len(p.scopes) - 1; i >= 0; i = p.nextScope(i) {
		if _, hidden := p.scopes[i][name]; hidden {
			return CType{}, false
		}
		if binding := p.linkedScopes[i][name]; binding != nil {
			if binding.Callee != nil || binding.Object != nil && p.linkedObjects[name] == binding.Object {
				return binding.Typ, true
			}
			return CType{}, false
		}
		if _, hidden := p.typedefs[i][name]; hidden || p.enumAtScope(i+2, name) != nil {
			return CType{}, false
		}
	}
	for _, param := range p.params {
		if param.Name == name {
			return CType{}, false
		}
	}
	if obj := p.objects[name]; obj != nil {
		return obj.Typ, true
	}
	if fn := p.functions[name]; fn != nil {
		return DeclarationFunctionType(fn), true
	}
	return CType{}, false
}

func (p *intParser) autoStaticObject(name string, pos SourcePosition, typ CType, init *IntExpression, specifiers cStorage) error {
	p.auditInlineStatic(typ, pos)
	obj := &IntObjectDecl{Name: fmt.Sprintf("$block.%d", len(p.blockObjects)), Pos: pos, Typ: typ, Internal: true, ThreadLocal: specifiers.threadLocal,
		objectAlignment: specifiers.objectAlignment(), alignedDefinition: specifiers.hasAlignment}
	if err := p.staticExpressionInitializer(obj, init); err != nil {
		return err
	}
	p.blockObjects = append(p.blockObjects, obj)
	p.linkedScopes[len(p.linkedScopes)-1][name] = &IntExpression{Op: "object", Typ: typ, Object: obj}
	return nil
}
