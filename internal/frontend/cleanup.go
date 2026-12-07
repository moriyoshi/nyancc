package frontend

import "strings"

// The cleanup attribute (docs/DESIGN-unwind.md 2.1). The parser turns it into
// an ordinary call statement, op "cleanup", that follows the object's
// declaration: fn(&object). The statement is never executed where it stands.
// planScopeActions finds every edge that leaves the object's scope and the
// lowering runs the call there, so each pass that walks statement expressions
// (reachability, address-taken marking, jump targets, setjmp checks) sees it.

// cleanupFunction resolves the identifier argument of a cleanup attribute at
// the declaration, with the scope rules of any identifier expression.
func (p *intParser) cleanupFunction(attr cAttribute) (*IntExpression, error) {
	name := attr.args[0]
	savedTokens, savedAt := p.tokens, p.at
	p.tokens, p.at = []PpToken{name}, 0
	expr, err := p.primary()
	p.tokens, p.at = savedTokens, savedAt
	if err != nil {
		if strings.Contains(err.Error(), "unknown identifier") {
			return nil, p.tokenErrorf(name, "cleanup function %q is not declared", name.Text)
		}
		return nil, p.tokenErrorf(name, "%v", err)
	}
	if expr.Op != "function" || !expr.Typ.IsFunction() {
		return nil, p.tokenErrorf(name, "%s attribute argument %q is not a function", attr.display(), name.Text)
	}
	return expr, nil
}

// checkCleanupFunction applies the constraints of 2.1 to fn used on an
// object of type typ.
func (p *intParser) checkCleanupFunction(attr cAttribute, fn *IntExpression, typ CType, object string) error {
	name := attr.args[0]
	sig := fn.Typ.Function
	if len(sig.Params) != 1 || sig.Variadic {
		return p.tokenErrorf(name, "cleanup function %q must take exactly one parameter (a pointer to %q's type)", name.Text, object)
	}
	if !sig.Result.IsVoid() {
		return p.tokenErrorf(name, "cleanup function %q must return void", name.Text)
	}
	param := sig.Params[0].Typ
	if !param.IsPointer() {
		return p.tokenErrorf(name, "cleanup function %q must take a pointer to the object", name.Text)
	}
	pointee := *param.Elem
	if pointee.IsVoid() {
		// void * and const void * accept any object pointer, but a qualifier of
		// the object cannot be dropped.
		if typ.Qualifiers()&^pointee.Qualifiers()&(CConst|CVolatile) != 0 {
			return p.tokenErrorf(name, "cleanup function %q takes %s, which drops a qualifier of %q", name.Text, param.Name, object)
		}
		return nil
	}
	if pointee.Qualifiers()&(CConst|CVolatile) != typ.Qualifiers()&(CConst|CVolatile) {
		return p.tokenErrorf(name, "cleanup function %q takes %s, whose pointee qualifiers differ from the type of %q (%s)", name.Text, param.Name, object, typ.Name)
	}
	if !CompatibleCType(pointee.Unqualified(), typ.Unqualified()) {
		return p.tokenErrorf(name, "cleanup function %q takes %s, which does not accept a pointer to the type of %q (%s)", name.Text, param.Name, object, typ.Name)
	}
	return nil
}

// cleanupCall builds fn(&object) for the object expression. The call is
// bound to the function the attribute named.
func (p *intParser) cleanupCall(fn, object *IntExpression) (*IntExpression, error) {
	param := fn.Typ.Function.Params[0].Typ.Unqualified()
	address := &IntExpression{Op: "addr", Typ: p.target.PointerTo(object.Typ), Left: object}
	arg, err := p.coerceCValue(address, param)
	if err != nil {
		return nil, p.Errorf("cleanup argument: %v", err)
	}
	return &IntExpression{Op: "call", Typ: TargetVoid, Arguments: []*IntExpression{arg}, Callee: fn.Callee, DirectCall: true}, nil
}

// cleanupStatement validates the attributes of one declared local and returns
// the statement that records its clean-up, or nil when there is none.
func (p *intParser) cleanupStatement(cleanups []cAttribute, index int, name string, pos SourcePosition) (*IntStatement, error) {
	if len(cleanups) == 0 {
		return nil, nil
	}
	if len(cleanups) > 1 {
		return nil, p.tokenErrorf(cleanups[1].tok, "object %q has more than one cleanup attribute", name)
	}
	attr := cleanups[0]
	fn, err := p.cleanupFunction(attr)
	if err != nil {
		return nil, err
	}
	typ := p.locals[index].Typ
	if err := p.checkCleanupFunction(attr, fn, typ, name); err != nil {
		return nil, err
	}
	call, err := p.cleanupCall(fn, &IntExpression{Op: "local", Typ: typ, Local: index})
	if err != nil {
		return nil, err
	}
	p.hasCleanup = true
	p.registerCleanupObject(name)
	return &IntStatement{Op: "cleanup", Pos: pos, Local: index, Expr: call}, nil
}

// checkCleanupSite rejects declarations the attribute cannot apply to.
func (p *intParser) checkCleanupSite(cleanups []cAttribute, name string, storage string, specifiers cStorage, typ CType, typedef bool) error {
	if len(cleanups) == 0 {
		return nil
	}
	at := cleanups[0]
	what := ""
	switch {
	case typedef:
		what = "a typedef"
	case typ.IsFunction():
		what = "a function"
	case specifiers.constexpr:
		what = "a constexpr object"
	case specifiers.threadLocal:
		what = "a thread_local object"
	case storage == "static":
		what = "a static object"
	case storage == "extern":
		what = "an extern declaration"
	case storage == "register":
		what = "a register object"
	}
	if what != "" {
		return p.tokenErrorf(at.tok, "%s attribute cannot be applied to %s (%q); it requires an automatic block-scope object", at.display(), what, name)
	}
	return nil
}

// parameterCleanups returns the statements that register the clean-ups of a
// function definition's parameters. They lead the body, in parameter order, so
// the plan runs them last (after every local) and in reverse parameter order.
// Taking the parameter's address gives it the stable memory home the call
// needs.
func (p *intParser) parameterCleanups(params []IntParameter, pos SourcePosition) ([]*IntStatement, error) {
	var result []*IntStatement
	for i, param := range params {
		if param.cleanup == nil {
			continue
		}
		attr := *param.cleanup
		fn, err := p.cleanupFunction(attr)
		if err != nil {
			return nil, err
		}
		if err := p.checkCleanupFunction(attr, fn, param.Typ, param.Name); err != nil {
			return nil, err
		}
		call, err := p.cleanupCall(fn, &IntExpression{Op: "parameter", Typ: param.Typ, Parameter: i})
		if err != nil {
			return nil, err
		}
		p.hasCleanup = true
		result = append(result, &IntStatement{Op: "cleanup", Pos: pos, Local: -1 - i, Expr: call})
	}
	return result, nil
}

// deferStatement parses the statement after [[nyancc::defer]]. The statement runs
// inline at every edge that leaves the enclosing scope, so what it contains is
// restricted (docs/DESIGN-unwind.md 2.1, 2.3): no label, case or default, no
// variably modified declaration, no return or goto, and break and continue
// only for loops inside it. Jumping into the enclosing scope past the defer is
// a constraint violation, as for a cleanup object.
func (p *intParser) deferStatement(pos SourcePosition, attr cAttribute) (*IntStatement, error) {
	if p.at >= len(p.tokens) {
		return nil, p.tokenErrorf(attr.tok, "nyancc::defer requires a statement")
	}
	savedLoop, savedSwitch := p.loopDepth, p.switchLabels
	p.loopDepth, p.switchLabels = 0, nil
	p.inDefer++
	body, err := p.secondaryBlock()
	p.inDefer--
	p.loopDepth, p.switchLabels = savedLoop, savedSwitch
	if err != nil {
		return nil, err
	}
	p.hasCleanup = true
	p.registerDeferScope(pos)
	return &IntStatement{Op: "defer", Pos: pos, ThenBranch: body}, nil
}
