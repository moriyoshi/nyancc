package frontend

// declaratorPart describes a derived type in order outward from the name.
type declaratorPart struct {
	identifierAttributes []cAttribute
	pointer              bool
	qualifiers           CQualifier
	count                int
	bound                *CArrayBound
	arrayQual            CQualifier
	arrayStatic          bool
	params               []IntParameter
	parameterScope       cParameterScope
	function             bool
	variadic             bool
}

// declarator builds derived types in reverse order from the identifier.
func (p *intParser) declarator(base TargetInt, abstract bool) (string, SourcePosition, TargetInt, error) {
	return p.parameterDeclarator(base, abstract, false)
}

// maxDeclaratorParts bounds the pointer, array and function derivations of one
// declarator; each adds a level to every type walk that follows.
const maxDeclaratorParts = 4096

func (p *intParser) parameterDeclarator(base TargetInt, abstract, parameter bool) (string, SourcePosition, TargetInt, error) {
	// A declaration that supports the cleanup attribute asks for it in the
	// declarator it parses itself, not in the ones nested in its parameters.
	allowCleanup := p.acceptCleanup
	p.acceptCleanup = false
	savedAllow := p.declaratorAllowCleanup
	p.declaratorAllowCleanup = allowCleanup
	defer func() { p.declaratorAllowCleanup = savedAllow }()
	name, pos, parts, err := p.declaratorParts(abstract, parameter)
	if err != nil {
		return "", pos, TargetInt{}, err
	}
	if len(parts) > maxDeclaratorParts {
		return "", pos, TargetInt{}, pos.Errorf("declarator has too many derived types (more than %d)", maxDeclaratorParts)
	}
	derivedIndex := 0
	for _, part := range parts {
		if part.identifierAttributes != nil {
			continue
		}
		if (part.arrayQual != 0 || part.arrayStatic) && (!parameter || derivedIndex != 0 || part.pointer || part.function) {
			return "", pos, TargetInt{}, pos.Errorf("array qualifiers and static require the outermost parameter array")
		}
		derivedIndex++
	}
	typ := base
	for i := len(parts) - 1; i >= 0; i-- {
		if parts[i].identifierAttributes != nil {
			continue
		} else if parts[i].pointer {
			typ = p.target.PointerTo(typ)
			typ, err = qualifyCType(typ, parts[i].qualifiers)
			if err != nil {
				return "", pos, TargetInt{}, pos.Errorf("%v", err)
			}
		} else if parts[i].function {
			if typ.IsArray() || typ.IsFunction() {
				return "", pos, TargetInt{}, pos.Errorf("a function cannot return an array or function type")
			}
			// A function returns the unqualified, non-atomic version of its
			// declared return type; qualifications beneath pointers remain.
			typ = FunctionType(typ.Unqualified(), parts[i].params, parts[i].variadic)
			typ.Function.parameterScope = parts[i].parameterScope
		} else {
			if typ.IsVoid() || typ.IsFunction() {
				return "", pos, TargetInt{}, pos.Errorf("invalid array element type")
			}
			typ, err = ArrayOf(typ, parts[i].count)
			typ.Bound = parts[i].bound
			typ.arrayParamQual = parts[i].arrayQual
			if err != nil {
				return "", pos, TargetInt{}, pos.Errorf("%v", err)
			}
		}
	}
	var identifierAttributes []cAttribute
	for _, part := range parts {
		context := attributeDeclaration
		if typ.IsFunction() {
			context = attributeFunction
		}
		toValidate := part.identifierAttributes
		if allowCleanup && !typ.IsFunction() {
			_, toValidate = splitCleanup(toValidate)
		}
		if err := validateAttributes(toValidate, context); err != nil {
			return "", pos, TargetInt{}, err
		}
		identifierAttributes = append(identifierAttributes, part.identifierAttributes...)
	}
	p.declaratorAttributes = identifierAttributes
	return name, pos, typ, nil
}

func (p *intParser) declaratorParts(abstract, parameter bool) (string, SourcePosition, []declaratorPart, error) {
	pos := p.Position()
	if err := p.enter(); err != nil {
		return "", pos, nil, err
	}
	defer p.leave()
	var pointers []CQualifier
	for p.peek() == "*" {
		p.at++
		attrs, err := p.attributeSpecifiers()
		if err != nil {
			return "", pos, nil, err
		}
		if err := validateAttributes(attrs, attributePointer); err != nil {
			return "", pos, nil, err
		}
		var q CQualifier
		for qualifier := typeQualifier(p.peek()); qualifier != 0; qualifier = typeQualifier(p.peek()) {
			q |= qualifier
			p.at++
		}
		pointers = append(pointers, q)
	}
	name := ""
	var parts []declaratorPart
	if p.startsGroupedDeclarator(abstract, parameter) {
		p.at++
		var err error
		name, pos, parts, err = p.declaratorParts(abstract, parameter)
		if err != nil {
			return "", pos, nil, err
		}
		if err = p.expect(")"); err != nil {
			return "", pos, nil, err
		}
	} else if p.at < len(p.tokens) && p.tokens[p.at].Kind == ppIdentifier && !isCKeyword(p.peek()) {
		name = p.peek()
		p.at++
		attrs, err := p.attributeSpecifiers()
		if err != nil {
			return "", pos, nil, err
		}
		if len(attrs) > 0 {
			parts = append(parts, declaratorPart{identifierAttributes: attrs})
		}
	} else if !abstract {
		return "", pos, nil, p.Errorf("expected declarator identifier, got %q", p.peek())
	}
	for p.peek() == "[" || p.peek() == "(" {
		if p.peek() == "(" {
			part, err := p.functionDeclaratorPart()
			if err != nil {
				return "", pos, nil, err
			}
			parts = append(parts, part)
			attrs, err := p.attributeSpecifiers()
			if err != nil {
				return "", pos, nil, err
			}
			if err := validateAttributes(attrs, attributeFunctionType); err != nil {
				return "", pos, nil, err
			}
			continue
		}
		p.at++
		part := declaratorPart{}
		qualifiersBeforeStatic := false
		for {
			if p.peek() == "static" {
				if part.arrayStatic {
					return "", pos, nil, p.Errorf("duplicate static in array declarator")
				}
				part.arrayStatic = true
				qualifiersBeforeStatic = part.arrayQual != 0
				p.at++
				continue
			}
			if q := typeQualifier(p.peek()); q != 0 {
				if part.arrayStatic && qualifiersBeforeStatic {
					return "", pos, nil, p.Errorf("array qualifiers cannot appear on both sides of static")
				}
				part.arrayQual |= q
				p.at++
				continue
			}
			break
		}
		if p.peek() == "*" && p.at+1 < len(p.tokens) && p.tokens[p.at+1].Text == "]" {
			if !parameter || p.arrayBoundExpressionDepth != 0 || part.arrayStatic {
				return "", pos, nil, p.Errorf("invalid star array bound: [*] is only allowed in the parameter declarations of a function prototype")
			}
			p.at++
			part.bound = p.newArrayBound(nil)
		} else if p.peek() != "]" {
			p.arrayBoundExpressionDepth++
			bound, err := p.expression(1)
			p.arrayBoundExpressionDepth--
			if err != nil {
				return "", pos, nil, err
			}
			if !bound.Typ.IsInteger() {
				return "", pos, nil, p.Errorf("expected integer array bound")
			}
			if err := checkIntConstantForm(bound); err != nil {
				part.bound = p.newArrayBound(bound)
			} else {
				value, err := foldIntConstant(bound)
				if err != nil {
					return "", pos, nil, p.Errorf("invalid constant array bound: %v", err)
				}
				n := exactIntValue(value, bound.Typ)
				// GNU zero-length array (glibc and Linux headers use T x[0] as
				// the last member): treated as a flexible array member.
				if n.Sign() < 0 || n.Sign() == 0 && !p.gnu || !n.IsInt64() || uint64(n.Int64()) > uint64(^uint(0)>>1) {
					return "", pos, nil, p.Errorf("expected positive integer array bound")
				}
				part.count = int(n.Int64())
			}
		} else if part.arrayStatic {
			return "", pos, nil, p.Errorf("static array parameter requires a bound")
		}
		if err := p.expect("]"); err != nil {
			return "", pos, nil, err
		}
		parts = append(parts, part)
		attrs, err := p.attributeSpecifiers()
		if err != nil {
			return "", pos, nil, err
		}
		if p.declaratorAllowCleanup {
			// int a[4] __attribute__((cleanup(f))): the object's attribute.
			// In the [[...]] spelling this position names the array type.
			var cleanups, rest []cAttribute
			for _, a := range attrs {
				if a.isCleanup() && a.asGNU {
					cleanups = append(cleanups, a)
				} else {
					rest = append(rest, a)
				}
			}
			attrs = rest
			if len(cleanups) != 0 {
				parts = append(parts, declaratorPart{identifierAttributes: cleanups})
			}
		}
		if err := validateAttributes(attrs, attributePointer); err != nil {
			return "", pos, nil, err
		}
	}
	for i := len(pointers) - 1; i >= 0; i-- {
		parts = append(parts, declaratorPart{pointer: true, qualifiers: pointers[i]})
	}
	return name, pos, parts, nil
}

// A leading '(' can group a declarator or begin a function parameter list.
func (p *intParser) startsGroupedDeclarator(abstract, parameter bool) bool {
	if p.peek() != "(" || p.at+1 >= len(p.tokens) {
		return false
	}
	next := p.tokens[p.at+1]
	switch next.Text {
	case "*", "(":
		return true
	case "[":
		// A double bracket introduces an attribute on the first parameter.
		return abstract && (p.at+2 >= len(p.tokens) || p.tokens[p.at+2].Text != "[")
	}
	if next.Kind != ppIdentifier || isCKeyword(next.Text) {
		return false
	}
	if !abstract {
		return true
	}
	if !parameter {
		return false
	}
	// In an ambiguous parameter declaration, a visible typedef name starts
	// the first parameter of a function declarator (6.7.7.4).
	_, typedef := p.typedefType(next.Text)
	return !typedef
}

type cParameterScope struct {
	tags        map[string]*CRecord
	enumerators map[string]*enumConstant
}

// The declarator retains its own parameter scope for use in a function
// definition. Nested declarators carry their scopes independently.
func (p *intParser) functionDeclaratorPart() (part declaratorPart, err error) {
	part.function = true
	p.at++
	if p.prototypeDepth > 0 {
		p.prototypeOuterParams = append(p.prototypeOuterParams, p.params)
		defer func() { p.prototypeOuterParams = p.prototypeOuterParams[:len(p.prototypeOuterParams)-1] }()
	} else {
		p.prototypeEnclosingParams = p.params
		defer func() { p.prototypeEnclosingParams = nil }()
	}
	p.prototypeDepth++
	p.tags = append(p.tags, make(map[string]*CRecord))
	saved := p.params
	p.params = nil
	defer func() {
		scopeIndex := len(p.tags) - 1
		part.parameterScope.tags = p.tags[scopeIndex]
		if scopeIndex < len(p.enumScopes) {
			part.parameterScope.enumerators = p.enumScopes[scopeIndex]
		}
		p.prototypeDepth--
		p.tags = p.tags[:scopeIndex]
		p.trimEnumScopes()
		p.params = saved
	}()

	if p.peek() == ")" {
		p.at++
		return part, nil
	}
	if p.peek() == "void" && p.at+1 < len(p.tokens) && p.tokens[p.at+1].Text == ")" {
		p.at += 2
		return part, nil
	}
	for {
		if p.peek() == "..." {
			p.at++
			if err := p.expect(")"); err != nil {
				return declaratorPart{}, err
			}
			part.variadic = true
			return part, nil
		}
		attrs, err := p.attributeSpecifiers()
		if err != nil {
			return declaratorPart{}, err
		}
		cleanups, attrs := splitCleanup(attrs)
		if err := validateAttributes(attrs, attributeDeclaration); err != nil {
			return declaratorPart{}, err
		}
		mark := p.arrayBoundMark()
		p.specifierCleanupOK = true
		typ, storage, err := p.declarationSpecifiers(true)
		if err != nil {
			return declaratorPart{}, err
		}
		cleanups = append(cleanups, p.specifierCleanups...)
		p.specifierCleanups = nil
		if storage.inline || storage.noReturnSpecifier {
			return declaratorPart{}, p.Errorf("function specifier requires a function declaration")
		}
		if storage.constexpr || storage.threadLocal || (storage.kind != "" && storage.kind != "register") {
			return declaratorPart{}, p.Errorf("invalid storage class for parameter")
		}
		p.acceptCleanup = true
		name, pos, typ, err := p.parameterDeclarator(typ, true, true)
		p.acceptCleanup = false
		if err != nil {
			return declaratorPart{}, err
		}
		declCleanups, _ := splitCleanup(p.declaratorAttributes)
		cleanups = append(cleanups, declCleanups...)
		bounds := p.takeArrayBounds(mark)
		if typ.IsArray() {
			q := typ.arrayParamQual
			typ = p.target.PointerTo(*typ.Elem)
			typ, err = qualifyCType(typ, q)
			if err != nil {
				return declaratorPart{}, pos.Errorf("%v", err)
			}
		}
		if typ.IsFunction() {
			typ = p.target.PointerTo(typ)
		}
		if typ.IsVoid() {
			// A typedef may denote void too; the special no-parameter form
			// depends on the type, not on the spelling of the specifier.
			if name == "" && typ.Qualifiers() == 0 && storage.kind == "" && !storage.hasAlignment && len(part.params) == 0 && p.peek() == ")" {
				p.at++
				return part, nil
			}
			return declaratorPart{}, pos.Errorf("void parameter must be the only parameter")
		}
		if err := storage.checkAlignment(typ); err != nil {
			return declaratorPart{}, pos.Errorf("%v", err)
		}
		for _, prior := range part.params {
			if name != "" && prior.Name == name {
				return declaratorPart{}, pos.Errorf("duplicate parameter %q", name)
			}
		}
		if name != "" && p.enumAtScope(len(p.tags)-1, name) != nil {
			return declaratorPart{}, pos.Errorf("conflicting parameter %q", name)
		}
		param := IntParameter{Name: name, Typ: typ, Bounds: bounds, Alignment: storage.alignment}
		if storage.kind == "register" {
			param.registerAddress = new(SourcePosition)
		}
		if len(cleanups) != 0 {
			if len(cleanups) > 1 {
				return declaratorPart{}, p.tokenErrorf(cleanups[1].tok, "parameter %q has more than one cleanup attribute", name)
			}
			if name == "" {
				return declaratorPart{}, p.tokenErrorf(cleanups[0].tok, "%s attribute requires a named parameter", cleanups[0].display())
			}
			if storage.kind == "register" {
				return declaratorPart{}, p.tokenErrorf(cleanups[0].tok, "%s attribute cannot be applied to register parameter %q; it needs an address", cleanups[0].display(), name)
			}
			param.cleanup = &cleanups[0]
		}
		part.params = append(part.params, param)
		p.params = part.params
		if p.peek() != "," {
			break
		}
		p.at++
	}
	if err := p.expect(")"); err != nil {
		return declaratorPart{}, err
	}
	return part, nil
}
