package frontend

// IsSetjmpCall identifies the reserved intrinsic used by <setjmp.h>.
func IsSetjmpCall(expr *IntExpression) bool {
	return expr != nil && expr.Op == "call" && expr.DirectCall && expr.Callee != nil && isReturnsTwiceName(expr.Callee.Name)
}

// isReturnsTwiceName names the built-ins that return twice: the setjmp
// family and getcontext and swapcontext (a context saved by them is resumed
// by setcontext or swapcontext).
func isReturnsTwiceName(name string) bool {
	switch name {
	case SetjmpSymbol, SigsetjmpSymbol, GetcontextSymbol, SwapcontextSymbol:
		return true
	}
	return false
}

// setjmpStoreType reports whether an integer object of type t can receive the
// call's value directly: the lowering converts and stores it with nothing
// else pending (bit-precise, atomic and floating types are left out).
func setjmpStoreType(t CType) bool {
	return t.IsInteger() && !t.BitPrecise && !t.IsAtomic()
}

// validateSetjmpContexts enforces C 7.13.1.1's restricted contexts, plus one
// documented extension: the call may be the entire initializer of an
// integer object, the entire right operand of a simple assignment to a plain
// integer variable that is a whole expression statement, or cast to void as a
// whole expression statement. Nothing is pending across the resumed return in
// those forms. The comparison's constant operand is folded so it cannot leave
// a pending computation across the resumed call.
func validateSetjmpContexts(root *IntStatement, params []IntParameter) (bool, error) {
	seen := false
	var scanExpr func(*IntExpression, *IntExpression, SourcePosition) error
	scanExpr = func(e, allowed *IntExpression, pos SourcePosition) error {
		if e == nil {
			return nil
		}
		if IsSetjmpCall(e) {
			seen = true
			if e != allowed {
				name := "setjmp"
				if e.Callee.Name == GetcontextSymbol || e.Callee.Name == SwapcontextSymbol {
					name = e.Callee.Name
				}
				return pos.Errorf("%s invocation in an invalid context", name)
			}
			allowed = nil
		}
		for _, bound := range e.Bounds {
			if bound != nil {
				if err := scanExpr(bound.Expr, allowed, pos); err != nil {
					return err
				}
			}
		}
		for _, child := range []*IntExpression{e.Left, e.Right, e.Otherwise} {
			if err := scanExpr(child, allowed, pos); err != nil {
				return err
			}
		}
		for _, arg := range e.Arguments {
			if err := scanExpr(arg, allowed, pos); err != nil {
				return err
			}
		}
		for _, init := range e.CompoundInit {
			if err := scanExpr(init.Expr, allowed, pos); err != nil {
				return err
			}
		}
		return nil
	}
	var visit func(*IntStatement, bool) error
	visit = func(s *IntStatement, forInit bool) error {
		if s == nil {
			return nil
		}
		var allowed *IntExpression
		e := s.Expr
		if e != nil {
			switch s.Op {
			case "if", "switch", "while", "do", "for":
				if IsSetjmpCall(e) {
					allowed = e
				} else if e.Op == "!" && IsSetjmpCall(e.Left) {
					allowed = e.Left
				} else {
					switch e.Op {
					case "<", "<=", ">", ">=", "==", "!=":
						var constant **IntExpression
						if IsSetjmpCall(e.Left) {
							allowed, constant = e.Left, &e.Right
						} else if IsSetjmpCall(e.Right) {
							allowed, constant = e.Right, &e.Left
						}
						if constant != nil {
							value, err := EvaluateIntConstant(*constant)
							if err != nil {
								allowed = nil
							} else {
								*constant = &IntExpression{Op: "literal", Typ: (*constant).Typ, Literal: value}
							}
						}
					}
				}
			case "expr":
				if !forInit {
					if IsSetjmpCall(e) {
						allowed = e
					} else if e.Op == "cast" && e.Typ.IsVoid() && IsSetjmpCall(e.Left) {
						allowed = e.Left
					} else if e.Op == "=" && IsSetjmpCall(e.Right) && (e.Left.Op == "local" || e.Left.Op == "object") &&
						setjmpStoreType(e.Left.Typ) && setjmpStoreType(e.Typ) {
						allowed = e.Right
					}
				}
			case "decl":
				if !forInit && IsSetjmpCall(e) && s.ArrayInit == nil && setjmpStoreType(s.Typ) {
					allowed = e
				}
			}
		}
		if err := scanExpr(e, allowed, s.Pos); err != nil {
			return err
		}
		if err := scanExpr(s.Update, nil, s.Pos); err != nil {
			return err
		}
		for _, b := range s.Bounds {
			if b != nil {
				if err := scanExpr(b.Expr, nil, s.Pos); err != nil {
					return err
				}
			}
		}
		for _, init := range s.ArrayInit {
			if err := scanExpr(init.Expr, nil, s.Pos); err != nil {
				return err
			}
		}
		for _, body := range StatementExpressionBodies(s) {
			if err := visit(body, false); err != nil {
				return err
			}
		}
		for _, child := range s.Statements {
			if err := visit(child, s.Op == "for"); err != nil {
				return err
			}
		}
		if err := visit(s.ThenBranch, false); err != nil {
			return err
		}
		return visit(s.ElseBranch, false)
	}
	for _, param := range params {
		for _, b := range param.Bounds {
			if b != nil {
				if err := scanExpr(b.Expr, nil, SourcePosition{}); err != nil {
					return seen, err
				}
			}
		}
	}
	err := visit(root, false)
	return seen, err
}
