package frontend

import "sort"

type IntStatement struct {
	FenvRound              FenvRounding
	FenvAccess             bool
	Bounds                 []*CArrayBound
	Op                     string
	Label                  string
	ScopeOnly              bool // A for statement that break and continue skip (nyancc::scope).
	CaseValue              uint64
	Pos                    SourcePosition
	Expr                   *IntExpression
	Update                 *IntExpression
	ArrayInit              []CInitElement
	Typ                    TargetInt
	Local                  int
	AllocaList             bool // The synthesized declaration of the alloca list (alloca.go).
	Statements             []*IntStatement
	ThenBranch, ElseBranch *IntStatement
}

// scopeDeclares reports whether block scope i holds any ordinary identifier,
// typedef name, linkage binding or enumerator.
func (p *intParser) scopeDeclares(i int) bool {
	return len(p.scopes[i]) != 0 || len(p.linkedScopes[i]) != 0 || len(p.typedefs[i]) != 0 || i+2 < len(p.enumScopes) && len(p.enumScopes[i+2]) != 0
}

// nextScope returns the next enclosing block scope below i that can hold a
// declaration, or -1. Visiting scopes with it instead of every index keeps
// an identifier lookup independent of how deeply blocks nest.
func (p *intParser) nextScope(i int) int {
	occupied := p.occupiedScopes
	if i >= len(p.scopes)-1 {
		if len(occupied) == 0 {
			return -1
		}
		return occupied[len(occupied)-1]
	}
	if k := sort.SearchInts(occupied, i); k > 0 {
		return occupied[k-1]
	}
	return -1
}

func (p *intParser) pushBlockScope() func() {
	vmMark := len(p.vmIdentifiers)
	localMark := len(p.locals)
	// Declarations only ever enter the innermost scope, so the scope being
	// closed over is final: lookups can skip it when it is empty.
	if n := len(p.scopes); n > 0 && p.scopeDeclares(n-1) {
		p.occupiedScopes = append(p.occupiedScopes, n-1)
	}
	p.scopes = append(p.scopes, make(map[string]int))
	p.linkedScopes = append(p.linkedScopes, make(map[string]*IntExpression))
	p.typedefs = append(p.typedefs, make(map[string]CType))
	p.tags = append(p.tags, make(map[string]*CRecord))
	return func() {
		p.vmIdentifiers = p.vmIdentifiers[:vmMark]
		for i := localMark; i < len(p.locals); i++ {
			if p.locals[i].ScopeEnd == 0 {
				p.locals[i].ScopeEnd = len(p.locals)
			}
		}
		p.scopes = p.scopes[:len(p.scopes)-1]
		if n := len(p.occupiedScopes); n != 0 && p.occupiedScopes[n-1] == len(p.scopes)-1 {
			p.occupiedScopes = p.occupiedScopes[:n-1]
		}
		p.linkedScopes = p.linkedScopes[:len(p.linkedScopes)-1]
		p.typedefs = p.typedefs[:len(p.typedefs)-1]
		p.tags = p.tags[:len(p.tags)-1]
		p.trimEnumScopes()
	}
}

// The body of a control statement has its own scope even when written
// without braces. Tags and enumerators may be declared inside expressions.
func (p *intParser) secondaryBlock() (*IntStatement, error) {
	popScope := p.pushBlockScope()
	defer popScope()
	s, err := p.statement()
	if err == nil && s.Op == "defer" {
		// The body is its own scope: the deferred statement runs when it ends.
		s = &IntStatement{Op: "block", Pos: s.Pos, Statements: []*IntStatement{s}}
	}
	return s, err
}

func (p *intParser) statement() (result *IntStatement, err error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer p.leave()
	mode := p.fenvAccess
	round := p.fenvRound
	defer func() {
		if result != nil {
			result.FenvAccess = mode
			result.FenvRound = round
		}
	}()
	pos := p.Position()
	if p.startsAttributedLabel() {
		s, err := p.attributedLabel()
		if err != nil {
			return nil, err
		}
		s.ThenBranch, err = p.statement()
		return s, err
	}
	if p.startsNamedLabel() {
		s, err := p.namedLabel()
		if err != nil {
			return nil, err
		}
		s.ThenBranch, err = p.statement()
		return s, err
	}
	if p.startsAttribute() {
		attrs, err := p.attributeSpecifiers()
		if err != nil {
			return nil, err
		}
		if err := validateAttributes(attrs, attributeStatement); err != nil {
			return nil, err
		}
		if p.peek() == ";" {
			return nil, p.Errorf("attributed expression statement requires an expression")
		}
		var scope, deferred *cAttribute
		for i := range attrs {
			switch {
			case attrs[i].isScope():
				if scope != nil {
					return nil, p.tokenErrorf(attrs[i].tok, "duplicate nyancc::scope attribute")
				}
				scope = &attrs[i]
			case attrs[i].isDefer():
				if deferred != nil {
					return nil, p.tokenErrorf(attrs[i].tok, "duplicate nyancc::defer attribute")
				}
				deferred = &attrs[i]
			}
		}
		if scope != nil && deferred != nil {
			return nil, p.tokenErrorf(deferred.tok, "nyancc::scope and nyancc::defer cannot apply to the same statement")
		}
		if scope != nil {
			if p.peek() != "for" {
				return nil, p.tokenErrorf(scope.tok, "nyancc::scope applies only to a for statement")
			}
			return p.forStatement(pos, true)
		}
		if deferred != nil {
			return p.deferStatement(pos, *deferred)
		}
		return p.statement()
	}
	switch p.peek() {
	case "{":
		return p.compoundStatement(cParameterScope{})
	case "switch":
		return p.switchStatement(pos)
	case "case", "default":
		s, err := p.currentSwitchLabel()
		if err != nil {
			return nil, err
		}
		s.ThenBranch, err = p.statement()
		return s, err
	case "for":
		return p.forStatement(pos, false)
	case "do":
		return p.doStatement(pos)
	case "while":
		popScope := p.pushBlockScope()
		defer popScope()
		p.at++
		if err := p.expect("("); err != nil {
			return nil, err
		}
		cond, err := p.fullExpression()
		if err != nil {
			return nil, err
		}
		cond = p.decay(cond)
		if !scalarCValue(cond) {
			return nil, p.Errorf("while condition must have scalar type")
		}
		if err := p.expect(")"); err != nil {
			return nil, err
		}
		p.loopDepth++
		body, err := p.secondaryBlock()
		p.loopDepth--
		if err != nil {
			return nil, err
		}
		return &IntStatement{Op: "while", Pos: pos, Expr: cond, ThenBranch: body}, nil
	case "break", "continue":
		op := p.peek()
		if op == "continue" && p.loopDepth == 0 {
			return nil, p.Errorf("continue outside a loop")
		}
		if op == "break" && p.loopDepth == 0 && len(p.switchLabels) == 0 {
			return nil, p.Errorf("break outside a loop or switch")
		}
		p.at++
		if err := p.expect(";"); err != nil {
			return nil, err
		}
		return &IntStatement{Op: op, Pos: pos}, nil
	case "if":
		popScope := p.pushBlockScope()
		defer popScope()
		p.at++
		if err := p.expect("("); err != nil {
			return nil, err
		}
		cond, err := p.fullExpression()
		if err != nil {
			return nil, err
		}
		cond = p.decay(cond)
		if !scalarCValue(cond) {
			return nil, p.Errorf("if condition must have scalar type")
		}
		if err := p.expect(")"); err != nil {
			return nil, err
		}
		thenBranch, err := p.secondaryBlock()
		if err != nil {
			return nil, err
		}
		s := &IntStatement{Op: "if", Pos: pos, Expr: cond, ThenBranch: thenBranch}
		if p.peek() == "else" {
			p.at++
			s.ElseBranch, err = p.secondaryBlock()
			if err != nil {
				return nil, err
			}
		}
		return s, nil
	case "goto":
		if p.inDefer > 0 {
			return nil, p.Errorf("a defer statement cannot contain goto")
		}
		p.at++
		name, err := p.identifier()
		if err != nil {
			return nil, err
		}
		if err := p.expect(";"); err != nil {
			return nil, err
		}
		p.gotos = append(p.gotos, gotoReference{name: name, pos: pos, vmScope: p.vmScopeSnapshot()})
		return &IntStatement{Op: "goto", Pos: pos, Label: name}, nil
	case "return":
		if p.inDefer > 0 {
			return nil, p.Errorf("a defer statement cannot contain return")
		}
		p.at++
		var expr *IntExpression
		if p.peek() != ";" {
			var err error
			expr, err = p.fullExpression()
			if err != nil {
				return nil, err
			}
		}
		if err := p.expect(";"); err != nil {
			return nil, err
		}
		return &IntStatement{Op: "return", Pos: pos, Expr: expr}, nil
	case ";":
		p.at++
		return &IntStatement{Op: "empty", Pos: pos}, nil
	default:
		expr, err := p.fullExpression()
		if err != nil {
			return nil, err
		}
		if err := p.expect(";"); err != nil {
			return nil, err
		}
		p.discardCheck(expr, pos)
		return &IntStatement{Op: "expr", Pos: pos, Expr: expr}, nil
	}
}

// isIntegerTypeStart recognizes the declaration specifiers supported by integerType.
func isIntegerTypeStart(s string) bool {
	switch s {
	case "signed", "unsigned", "char", "short", "int", "long":
		return true
	}
	return false
}

func (p *intParser) declaration() ([]*IntStatement, error) {
	attributed := p.startsAttribute()
	attrs, err := p.attributeSpecifiers()
	if err != nil {
		return nil, err
	}
	if attributed && p.peek() == ";" {
		return p.attributeDeclaration(attrs)
	}
	leadCleanups, attrs := splitCleanup(attrs)
	if p.startsAutoInference() {
		if err := validateAttributes(attrs, attributeDeclaration); err != nil {
			return nil, err
		}
		p.autoCleanups = leadCleanups
		defer func() { p.autoCleanups = nil }()
		return p.autoLocalDeclaration()
	}
	boundMark := p.arrayBoundMark()
	p.specifierCleanupOK = true
	typ, specifiers, err := p.declarationSpecifiers(true)
	if err != nil {
		return nil, err
	}
	leadCleanups = append(leadCleanups, p.specifierCleanups...)
	p.specifierCleanups = nil
	if specifiers.constexpr {
		if err := p.checkCleanupSite(leadCleanups, "", "", specifiers, typ, false); err != nil {
			return nil, err
		}
		if specifiers.inline || specifiers.noReturnSpecifier {
			return nil, p.Errorf("function specifier requires a function declaration")
		}
		if err := validateAttributes(attrs, attributeDeclaration); err != nil {
			return nil, err
		}
		return p.typedConstexprDeclaration(typ, specifiers, nil)
	}
	storage := specifiers.kind
	isTypedef := storage == "typedef"
	if p.peek() == ";" {
		if specifiers.inline || specifiers.noReturnSpecifier {
			return nil, p.Errorf("function specifier requires a function declaration")
		}
		if !specifiers.standaloneTag || storage != "" || specifiers.threadLocal || specifiers.hasAlignment || attributed {
			return nil, p.Errorf("declaration requires a declarator")
		}
		p.at++
		return nil, nil
	}
	var result []*IntStatement
	for {
		p.acceptCleanup = true
		name, pos, declaredType, err := p.declarator(typ, false)
		p.acceptCleanup = false
		if err != nil {
			return nil, err
		}
		declCleanups, _ := splitCleanup(p.declaratorAttributes)
		cleanups := append(append([]cAttribute(nil), leadCleanups...), declCleanups...)
		if err := p.checkCleanupSite(cleanups, name, specifiers.kind, specifiers, declaredType, isTypedef); err != nil {
			return nil, err
		}
		if (specifiers.inline || specifiers.noReturnSpecifier) && (isTypedef || !declaredType.IsFunction()) {
			return nil, pos.Errorf("function specifier requires a function declaration")
		}
		if declaredType.IsFunction() && !isTypedef {
			if err := p.checkHostedMainSpecifier(name, pos, specifiers); err != nil {
				return nil, err
			}
		}
		if specifiers.threadLocal && (declaredType.IsFunction() || storage != "static" && storage != "extern") {
			return nil, pos.Errorf("block thread_local requires static or extern object")
		}
		bounds := p.takeArrayBounds(boundMark)
		if err := validateDeclaratorAttributes(attrs, declaredType, isTypedef); err != nil {
			return nil, err
		}
		if isTypedef {
			if err := validateAttributes(p.declaratorAttributes, attributeDeclaration); err != nil {
				return nil, err
			}
		}
		if err := specifiers.checkAlignment(declaredType); err != nil {
			return nil, pos.Errorf("%v", err)
		}
		if p.inDefer > 0 && declaredType.isVariablyModified() {
			return nil, pos.Errorf("a defer statement cannot declare a variably modified type")
		}
		if declaredType.isVariablyModified() && (storage == "extern" || declaredType.IsFunction() && !isTypedef) {
			return nil, pos.Errorf("variably modified identifier cannot have linkage")
		}
		if p.enumAtScope(len(p.tags)-1, name) != nil {
			return nil, pos.Errorf("conflicting declaration of %q", name)
		}
		scope := p.scopes[len(p.scopes)-1]
		typeScope := p.typedefs[len(p.typedefs)-1]
		if prior, ok := typeScope[name]; ok && (!isTypedef || declaredType.isVariablyModified() || prior.isVariablyModified() || !sameCType(prior, declaredType)) {
			return nil, pos.Errorf("integer function: conflicting declaration of %q", name)
		}
		if _, ok := scope[name]; ok {
			return nil, pos.Errorf("integer function: duplicate local %q", name)
		}
		if _, ok := p.linkedScopes[len(p.linkedScopes)-1][name]; ok && (isTypedef || storage != "extern" && !declaredType.IsFunction()) {
			return nil, pos.Errorf("conflicting declaration of %q", name)
		}
		if len(p.scopes) == 1 {
			for _, param := range p.params {
				if param.Name == name {
					return nil, pos.Errorf("integer function: duplicate parameter %q", name)
				}
			}
		}
		if isTypedef {
			if p.peek() == "=" {
				return nil, p.Errorf("invalid typedef declarator")
			}
			typeScope[name] = declaredType
			p.adviseTypedef(true, name, attrs, p.declaratorAttributes)
			p.registerVMIdentifier(name, declaredType)
			if len(bounds) != 0 {
				result = append(result, &IntStatement{Op: "vm_bounds", Pos: pos, Bounds: bounds})
			}
			if p.peek() != "," {
				break
			}
			p.at++
			continue
		}
		if storage == "static" || storage == "extern" || declaredType.IsFunction() {
			if declaredType.IsArray() && (declaredType.IsVLA() || declaredType.Elem.IsVLA()) {
				return nil, pos.Errorf("variable length array cannot have static storage")
			}
			if declaredType.IsFunction() && storage != "" && storage != "extern" {
				return nil, pos.Errorf("invalid storage class for function")
			}
			noreturn := hasNoReturnAttribute(attrs) || hasNoReturnAttribute(p.declaratorAttributes)
			if declaredType.IsFunction() {
				if err := p.checkGoABIBlockDeclaration(name, pos, attrs); err != nil {
					return nil, err
				}
			}
			if err := p.bindBlockDeclaration(name, pos, declaredType, specifiers, noreturn); err != nil {
				return nil, err
			}
			p.adviseBound(name, attrs, p.declaratorAttributes)
			p.registerVMIdentifier(name, declaredType)
			if len(bounds) != 0 {
				result = append(result, &IntStatement{Op: "vm_bounds", Pos: pos, Bounds: bounds})
			}
			if p.peek() != "," {
				break
			}
			p.at++
			continue
		}
		if declaredType.IsVoid() || declaredType.IsFunction() {
			return nil, pos.Errorf("integer function: invalid local object type %s", declaredType.Name)
		}
		if !declaredType.IsVLA() && declaredType.Size() == 0 && (!declaredType.isIncompleteArray() || p.peek() != "=") {
			return nil, pos.Errorf("integer function: local object has incomplete type")
		}
		index := len(p.locals)
		p.locals = append(p.locals, IntLocal{Name: name, Typ: declaredType, register: storage == "register", Alignment: specifiers.alignment})
		scope[name] = index
		p.adviseLocal(index, attrs, p.declaratorAttributes)
		p.registerVMIdentifier(name, declaredType)
		var init *IntExpression
		var arrayInit []CInitElement
		if p.peek() == "=" {
			p.at++
			if declaredType.IsVLA() {
				if p.peek() != "{" {
					return nil, p.Errorf("variable length array requires an empty initializer")
				}
				p.at++
				if p.peek() != "}" {
					return nil, p.Errorf("variable length array requires an empty initializer")
				}
				p.at++
				arrayInit = make([]CInitElement, 0)
			} else if declaredType.IsArray() || p.peek() == "{" {
				declaredType, arrayInit, err = p.completeArrayInitializer(declaredType)
				if err != nil {
					return nil, err
				}
				p.locals[index].Typ = declaredType
			} else {
				init, err = p.expression(1)
				if err != nil {
					return nil, err
				}
				init, err = p.coerceValue(init, declaredType)
				if err != nil {
					return nil, p.Errorf("initializer: %v", err)
				}
			}
		}
		result = append(result, &IntStatement{Op: "decl", Pos: pos, Local: index, Typ: declaredType, Expr: init, ArrayInit: arrayInit, Bounds: bounds})
		if cleanup, err := p.cleanupStatement(cleanups, index, name, pos); err != nil {
			return nil, err
		} else if cleanup != nil {
			result = append(result, cleanup)
		}
		if p.peek() != "," {
			break
		}
		p.at++
	}
	if err := p.expect(";"); err != nil {
		return nil, err
	}
	return result, nil
}

func (p *intParser) coerceReturns(s *IntStatement, result TargetInt) error {
	if s == nil {
		return nil
	}
	if s.Op == "return" {
		if result.IsVoid() {
			if s.Expr != nil {
				return s.Pos.Errorf("void function cannot return a value")
			}
			return nil
		}
		if s.Expr == nil {
			return s.Pos.Errorf("non-void function must return a value")
		}
		var err error
		s.Expr, err = p.coerceCValue(s.Expr, result)
		if err != nil {
			return s.Pos.Errorf("return: %v", err)
		}
	}
	for _, child := range s.Statements {
		if err := p.coerceReturns(child, result); err != nil {
			return err
		}
	}
	if err := p.coerceReturns(s.ThenBranch, result); err != nil {
		return err
	}
	return p.coerceReturns(s.ElseBranch, result)
}
