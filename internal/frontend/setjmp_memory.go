package frontend

// The memory rule of a function that contains a returns-twice call
// (docs/DESIGN-unwind.md 3.2, "Memory treatment").
//
// nyanjit's Checkpoint does not restore registers. A function that holds one
// writes every dirty variable to its home and every live value to a frame
// slot at the checkpoint, never reuses those slots, and pins nothing. The
// second return therefore sees each variable as it was at the checkpoint, not
// as it was when the jump happened. C makes the value of a local that
// changed after the call indeterminate; nyancc makes it the value at the time
// of the jump, which needs the object to live in memory.
//
// An object has to live in memory only when, for some returns-twice call S
// (a setjmp-family or context call, or the checkpoint of a try statement),
//
//	(a) it can be modified after S and before a second return of S, and
//	(b) it can be read after the second return.
//
// Both are decided over one region R(S): the statements that can execute
// after S has returned, in the order of the function's tree, that is
//
//   - the statement that holds S and everything after it in a pre-order walk
//     of the function (the rest of its blocks, the code after its blocks);
//   - every loop that holds S, whole, since the next iteration runs the code
//     before S again, and the condition and update of a loop that holds S.
//
// Anything the analysis cannot place keeps the blunt rule (every local and
// parameter in memory): a goto, a variably modified local, a defer statement,
// or a statement it does not know. A clean-up statement only runs a function
// on the address of its object, so it needs no rule of its own. Objects whose
// address is taken (including by a clean-up attribute, a compound literal,
// va_start and the like), arrays, records, atomics, volatile objects and
// over-aligned objects live in memory for their own reasons.
//
// What counts as a write to a scalar local or parameter: an assignment,
// compound assignment, increment or decrement of the object itself, a
// declaration with an initializer, and any appearance inside va_*,
// atomic and checked-integer built-ins. The object that receives the result
// of S itself (r = setjmp(jb); int r = setjmp(jb);) is not written "after" S:
// the store happens after the return on both paths and replaces whatever the
// register or home held.
//
// Setting NYANCC_BLUNT_SETJMP=1 in the environment (read by the lowering in
// the root package, not here) or SourceOptions.BluntReturnsTwiceMemory
// (-fblunt-setjmp-memory in cmd/nyancc) restores the blunt rule for every
// function; tests use it to run one program under both.

type returnsTwiceSite struct {
	index  int            // pre-order index of the statement that holds the call
	target *IntExpression // the object that receives the call's value, or nil
	local  int            // decl target
	decl   bool
}

type returnsTwiceItem struct {
	stmt *IntStatement
	end  int // one past the last pre-order index of the subtree
}

// ReturnsTwiceMemory returns which locals and parameters must live in memory
// because of the function's returns-twice calls. blunt reports that every
// object must (the whole function is kept conservative).
func ReturnsTwiceMemory(fn *IntFunction) (locals, params []bool, blunt bool) {
	locals = make([]bool, len(fn.Locals))
	params = make([]bool, len(fn.Params))
	if !fn.HasSetjmp && !fn.HasTry {
		return locals, params, false
	}
	if fn.BluntMemory || fn.Persist {
		return nil, nil, true
	}
	for _, local := range fn.Locals {
		if local.Typ.IsVLA() {
			return nil, nil, true
		}
	}
	// Linearize the tree in pre-order.
	var items []returnsTwiceItem
	var sites []returnsTwiceSite
	unknown := false
	var walk func(*IntStatement)
	walk = func(stmt *IntStatement) {
		if stmt == nil {
			return
		}
		index := len(items)
		items = append(items, returnsTwiceItem{stmt: stmt})
		switch stmt.Op {
		case "goto", "defer":
			unknown = true
		case "label", "case", "default", "block", "empty", "vm_bounds", "fallthrough", "unwindref",
			"expr", "return", "if", "decl", "while", "for", "do", "switch", "break", "continue", "cleanup":
		default:
			unknown = true
		}
		if len(StatementExpressionBodies(stmt)) != 0 {
			unknown = true // a statement expression: the blunt rule (every local in memory)
		}
		eachStatementExpression(stmt, func(e *IntExpression) {
			WalkExpression(e, func(e *IntExpression) {
				if e.Op != "call" || e.Callee == nil {
					return
				}
				if (e.DirectCall && isReturnsTwiceName(e.Callee.Name)) || e.Callee.Name == TryEnterSymbol {
					site := returnsTwiceSite{index: index}
					switch {
					case stmt.Op == "decl" && stmt.Expr == e:
						site.decl, site.local = true, stmt.Local
					case stmt.Op == "expr" && stmt.Expr != nil && stmt.Expr.Op == "=" && stmt.Expr.Right == e:
						site.target = stmt.Expr.Left
					}
					sites = append(sites, site)
				}
			})
		})
		for _, child := range stmt.Statements {
			walk(child)
		}
		walk(stmt.ThenBranch)
		walk(stmt.ElseBranch)
		items[index].end = len(items)
	}
	for _, stmt := range fn.Statements {
		walk(stmt)
	}
	if unknown || len(sites) == 0 {
		return nil, nil, true
	}
	for _, site := range sites {
		// The region: from the statement of the call to the end, plus every
		// loop around it (or itself) as a whole.
		in := make([]bool, len(items))
		for i := site.index; i < len(items); i++ {
			in[i] = true
		}
		for i := 0; i <= site.index; i++ {
			switch items[i].stmt.Op {
			case "while", "for", "do":
				if items[i].end > site.index {
					for k := i; k < items[i].end; k++ {
						in[k] = true
					}
				}
			}
		}
		written := make([]bool, len(fn.Locals)+len(fn.Params))
		read := make([]bool, len(fn.Locals)+len(fn.Params))
		slot := func(e *IntExpression) int {
			switch e.Op {
			case "local":
				if e.Local >= 0 && e.Local < len(fn.Locals) {
					return e.Local
				}
			case "parameter":
				if e.Parameter >= 0 && e.Parameter < len(fn.Params) {
					return len(fn.Locals) + e.Parameter
				}
			}
			return -1
		}
		skipped := map[*IntExpression]bool{}
		for i, item := range items {
			if !in[i] {
				continue
			}
			stmt := item.stmt
			if stmt.Op == "decl" && (stmt.Expr != nil || stmt.ArrayInit != nil) && stmt.Local >= 0 && stmt.Local < len(fn.Locals) {
				if !(site.decl && i == site.index && stmt.Local == site.local) {
					written[stmt.Local] = true
				}
			}
			eachStatementExpression(stmt, func(root *IntExpression) {
				WalkExpression(root, func(e *IntExpression) {
					switch e.Op {
					case "local", "parameter":
						if skipped[e] {
							return
						}
						if k := slot(e); k >= 0 {
							read[k] = true
						}
					case "=":
						if k := slot(e.Left); k >= 0 {
							if !(e.Left == site.target && i == site.index) {
								written[k] = true
							}
							skipped[e.Left] = true
						} else {
							markWrittenTarget(e.Left, slot, written)
						}
					case "compound", "postupdate":
						markWrittenTarget(e.Left, slot, written)
					case "va_start", "va_arg", "va_copy", "va_end", "atomic_builtin", "checked_integer":
						WalkExpression(e, func(inner *IntExpression) {
							if k := slot(inner); k >= 0 {
								written[k] = true
							}
						})
					}
				})
			})
		}
		for k := range written {
			if !written[k] || !read[k] {
				continue
			}
			if k < len(fn.Locals) {
				locals[k] = true
			} else {
				params[k-len(fn.Locals)] = true
			}
		}
	}
	return locals, params, false
}

// markWrittenTarget marks the locals and parameters that an assignment to
// the lvalue e modifies. A write through a pointer modifies no local: an
// object whose address was taken lives in memory anyway.
func markWrittenTarget(e *IntExpression, slot func(*IntExpression) int, written []bool) {
	if e == nil {
		return
	}
	switch e.Op {
	case "local", "parameter":
		if k := slot(e); k >= 0 {
			written[k] = true
		}
	case "member":
		markWrittenTarget(e.Left, slot, written)
	case "deref", "object", "string":
	default:
		// An lvalue shape the analysis does not know: everything in it.
		WalkExpression(e, func(inner *IntExpression) {
			if k := slot(inner); k >= 0 {
				written[k] = true
			}
		})
	}
}

// eachStatementExpression visits the expressions a statement holds itself
// (not those of its child statements).
func eachStatementExpression(stmt *IntStatement, visit func(*IntExpression)) {
	for _, bound := range stmt.Bounds {
		if bound != nil && bound.Expr != nil {
			visit(bound.Expr)
		}
	}
	if stmt.Expr != nil {
		visit(stmt.Expr)
	}
	if stmt.Update != nil {
		visit(stmt.Update)
	}
	for _, elem := range stmt.ArrayInit {
		if elem.Expr != nil {
			visit(elem.Expr)
		}
	}
}
