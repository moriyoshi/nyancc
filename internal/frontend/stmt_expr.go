package frontend

// GNU statement expressions: ({ statements; expression; }) (-std=gnu23 only).
//
// The expression has Op "stmt_expr". Body is the block without its last
// statement when that is an expression statement, and Left is that last
// expression, converted as for any rvalue; the value of the construct. When
// the block does not end in an expression statement Left is nil and the type
// is void. Locals declared in the block are ordinary function locals; the
// scope actions (VLA release, clean-up) of the block run after Left has been
// evaluated and its value copied out.
//
// A jump into a statement expression is an error, as in gcc: the block is
// entered with a scope entry that no label inside it shares with a jump from
// outside (vm_scope.go). Jumps out (goto, break, continue, return) are
// allowed and run the scope actions in between (vla_scopes.go).

// scopeMarkStmtExpr marks the scope entry of a statement expression.
const scopeMarkStmtExpr = "\x03"

func (p *intParser) startsStatementExpression() bool {
	return p.peek() == "(" && p.at+1 < len(p.tokens) && p.tokens[p.at+1].Text == "{" && p.tokens[p.at+1].Kind == ppPunctuator
}

// statementExpression parses ( compound-statement ) at the current "(".
func (p *intParser) statementExpression() (*IntExpression, error) {
	pos := p.Position()
	if !p.gnu {
		return nil, pos.Errorf("a statement expression is a GNU extension (use -std=gnu23)")
	}
	if p.currentFunctionName == "" {
		return nil, pos.Errorf("a statement expression is allowed only inside a function")
	}
	p.at++ // (
	mark := len(p.vmIdentifiers)
	p.registerScopeEntry(scopeMarkStmtExpr + "")
	body, err := p.compoundStatement(cParameterScope{})
	p.vmIdentifiers = p.vmIdentifiers[:mark]
	if err != nil {
		return nil, err
	}
	if err := p.expect(")"); err != nil {
		return nil, err
	}
	e := &IntExpression{Op: "stmt_expr", Typ: TargetVoid, Body: body}
	if n := len(body.Statements); n != 0 && body.Statements[n-1].Op == "expr" {
		last := p.decay(body.Statements[n-1].Expr)
		e.Left, e.Typ = last, last.Typ.Unqualified()
		body.Statements = body.Statements[:n-1]
	}
	return e, nil
}

// StatementExpressionBodies returns the bodies of the statement expressions
// written directly in the statement's own expressions (not those in its
// sub-statements, which have their own walk, nor those nested in another
// statement expression's body).
func StatementExpressionBodies(s *IntStatement) []*IntStatement {
	var bodies []*IntStatement
	visit := func(e *IntExpression) {
		if e.Op == "stmt_expr" {
			bodies = append(bodies, e.Body)
		}
	}
	for _, bound := range s.Bounds {
		walkExpression(bound.Expr, visit, false)
	}
	walkExpression(s.Expr, visit, false)
	walkExpression(s.Update, visit, false)
	for _, elem := range s.ArrayInit {
		walkExpression(elem.Expr, visit, false)
	}
	return bodies
}

// walkBodyExpressions visits every expression of a statement tree.
func walkBodyExpressions(s *IntStatement, visit func(*IntExpression)) {
	if s == nil {
		return
	}
	for _, bound := range s.Bounds {
		walkExpression(bound.Expr, visit, true)
	}
	walkExpression(s.Expr, visit, true)
	walkExpression(s.Update, visit, true)
	for _, elem := range s.ArrayInit {
		walkExpression(elem.Expr, visit, true)
	}
	for _, child := range s.Statements {
		walkBodyExpressions(child, visit)
	}
	walkBodyExpressions(s.ThenBranch, visit)
	walkBodyExpressions(s.ElseBranch, visit)
}
