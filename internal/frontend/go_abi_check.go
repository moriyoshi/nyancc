package frontend

// The restrictions on [[nyancc::go_abi]] functions that can be decided from the
// parsed and linked program (docs/STUDY-go-abi.md section 5). They are compile
// errors, never fallbacks: a go_abi function runs on the goroutine stack with a
// registered frame, and anything that cannot be proved sound there is refused
// with its position.
//
//	G1  no setjmp/longjmp/context functions/checkpoints
//	G1b no try, raise, clean-up attributes or defer (not yet supported)
//	G5  scalar signature (records, complex, long double need nyanjit R3 stage 3)
//	G6  thread-affine state is handled by the thread pin (go_abi_pin.go)
//	G9  a go_abi function has no C-ABI entry: C-ABI code cannot call it or take
//	    its address
//
// The object-level rules (pointers to locals) are in go_abi_objects.go.

import (
	"fmt"
	"strings"
)

// goABIJumpNames are functions that move the stack pointer or the flow of
// control in ways a goroutine stack that the runtime moves cannot support.
var goABIJumpNames = map[string]bool{
	"setjmp": true, "_setjmp": true, "sigsetjmp": true, "__sigsetjmp": true,
	"longjmp": true, "_longjmp": true, "siglongjmp": true,
	"getcontext": true, "setcontext": true, "makecontext": true, "swapcontext": true,
	"__nyancc_setjmp": true, "__nyancc_sigsetjmp": true, "__nyancc_resume": true,
	CheckpointStartSymbol: true, SyscallSymbol: true,
}

// goABIWalker visits the statements and expressions of a function with the
// innermost statement in hand, for positions.
func GoABIWalk(fn *IntFunction, visit func(stmt *IntStatement, expr *IntExpression), statement func(*IntStatement)) {
	var stmtWalk func(*IntStatement)
	stmtWalk = func(stmt *IntStatement) {
		if stmt == nil {
			return
		}
		if statement != nil {
			statement(stmt)
		}
		exprs := []*IntExpression{stmt.Expr, stmt.Update}
		for _, bound := range stmt.Bounds {
			exprs = append(exprs, bound.Expr)
		}
		for _, elem := range stmt.ArrayInit {
			exprs = append(exprs, elem.Expr)
		}
		for _, e := range exprs {
			WalkOwnExpression(e, func(e *IntExpression) { visit(stmt, e) })
		}
		for _, body := range StatementExpressionBodies(stmt) {
			stmtWalk(body)
		}
		for _, child := range stmt.Statements {
			stmtWalk(child)
		}
		stmtWalk(stmt.ThenBranch)
		stmtWalk(stmt.ElseBranch)
	}
	first := SourcePosition{}
	if len(fn.Statements) != 0 {
		first = fn.Statements[0].Pos
	}
	head := &IntStatement{Pos: first}
	for _, param := range fn.Params {
		for _, bound := range param.Bounds {
			WalkExpression(bound.Expr, func(e *IntExpression) { visit(head, e) })
		}
	}
	for _, stmt := range fn.Statements {
		stmtWalk(stmt)
	}
}

// GoABIPosition is where an expression was written, as far as the parser kept
// it: the call site of a call, the statement otherwise.
func GoABIPosition(stmt *IntStatement, expr *IntExpression) (SourcePosition, string) {
	if expr != nil && expr.Site != nil {
		return expr.Site.Position(), expr.Site.Note()
	}
	if stmt != nil {
		return stmt.Pos, ""
	}
	return SourcePosition{}, ""
}

// GoABIError is a diagnostic that already has a position and names the
// function, so callers do not wrap it again.
type GoABIError struct{ error }

func GoABIErrorf(pos SourcePosition, note string, fn *IntFunction, format string, args ...any) error {
	if pos == (SourcePosition{}) {
		pos = fn.GoABIPos
	}
	return &GoABIError{pos.Errorf("go_abi function %q: %s%s", fn.Name, fmt.Sprintf(format, args...), note)}
}

// checkGoABIProgram applies the link-level rules to every definition.
func checkGoABIProgram(program *LinkedIntProgram, definitions []*intLinkSymbol, inlines []*IntFunction, objects []*intLinkObject) (callees map[string]bool, err error) {
	var goABIDefinitions []*IntFunction
	for _, sym := range definitions {
		if sym.definition.GoABI {
			goABIDefinitions = append(goABIDefinitions, sym.definition.Definition)
		}
	}
	if len(goABIDefinitions) == 0 && len(program.goCallouts) == 0 {
		return nil, nil
	}
	// G9: only go_abi bodies reach a go_abi function.
	reachedFrom := func(fn *IntFunction, name string) error {
		var err error
		directCallees := make(map[*IntExpression]bool)
		GoABIWalk(fn, func(stmt *IntStatement, expr *IntExpression) {
			if expr.Op == "call" && expr.DirectCall && expr.Left != nil {
				directCallees[expr.Left] = true
			}
			if err != nil || expr.Op != "function" && expr.Op != "call" || expr.Callee == nil || !expr.Callee.GoABI && expr.Callee.GoCallout == nil || directCallees[expr] {
				return
			}
			if expr.Callee.GoCallout != nil {
				pos, note := GoABIPosition(stmt, expr)
				if pos == (SourcePosition{}) {
					pos = expr.Callee.Pos
				}
				if shown, ok := GoRuntimeName(expr.Callee.Name); ok {
					err = pos.Errorf("%s (<nyancc/go.h>) is called in %q, which is not a go_abi function: goroutine and channel operations block or call into Go's runtime, which only a go_abi body can do; mark %q with [[nyancc::go_abi]]%s", shown, name, name, note)
					return
				}
				err = pos.Errorf("Go function %q (extern \"Go\" without a definition) is used in %q, which is not a go_abi function: only a go_abi body can call a Go function directly; a C-ABI body would need a callback thunk, which does not exist%s", expr.Callee.Name, name, note)
				return
			}
			pos, note := GoABIPosition(stmt, expr)
			if pos == (SourcePosition{}) {
				pos = expr.Callee.GoABIPos
			}
			if expr.Op == "call" && expr.DirectCall {
				err = pos.Errorf("go_abi function %q is called from %q, which is not a go_abi function: a Go-ABI body has no C-ABI entry, so only other go_abi functions and Go callers (Program.Call, GoFunc) can enter it%s", expr.Callee.Name, name, note)
			} else if expr.Op == "function" {
				err = pos.Errorf("the address of go_abi function %q is taken in %q: a Go-ABI body has no C-ABI entry that a function pointer could hold%s", expr.Callee.Name, name, note)
			}
		}, nil)
		return err
	}
	for _, sym := range definitions {
		if !sym.definition.GoABI {
			if err := reachedFrom(sym.definition.Definition, sym.definition.Name); err != nil {
				return nil, err
			}
		}
	}
	for _, fn := range inlines {
		if err := reachedFrom(fn, fn.Name); err != nil {
			return nil, err
		}
	}
	for _, obj := range objects {
		holder := &IntFunction{Name: obj.definition.Name, Statements: []*IntStatement{{Pos: obj.definition.Pos, Expr: obj.definition.Initializer, ArrayInit: obj.definition.ArrayInit}}}
		if err := reachedFrom(holder, obj.definition.Name); err != nil {
			return nil, err
		}
	}
	// Every nyancc function a go_abi body calls directly is entered from Go's
	// cross-call bridge, not from nyancc code: it must register a boundary when
	// the program unwinds, so that a raise cannot unwind into Go frames.
	if err := analyzeGoABIUnwind(program, goABIDefinitions); err != nil {
		return nil, err
	}
	callees = make(map[string]bool)
	for _, fn := range goABIDefinitions {
		if err := checkGoABIBody(program, fn); err != nil {
			return nil, err
		}
		fn.GoABIPin = goABIThreadState(fn)
		GoABIWalk(fn, func(_ *IntStatement, expr *IntExpression) {
			if expr.Op == "call" && expr.DirectCall && expr.Callee != nil && !expr.Callee.GoABI && (!expr.Callee.ChainCallee || TakesFrameAddress(expr)) {
				if target, ok := program.Targets[expr.Callee]; ok {
					callees[target] = true
				}
			}
		}, nil)
	}
	return callees, nil
}

// checkGoABIBody applies the rules that look at one go_abi function.
func checkGoABIBody(program *LinkedIntProgram, fn *IntFunction) error {
	if err := checkGoABISignature(fn, program.Target); err != nil {
		return err
	}
	if fn.HasSetjmp {
		return GoABIErrorf(fn.GoABIPos, "", fn, "setjmp, getcontext and the other checkpoint functions are not available: the Go runtime moves Go stacks, so a saved stack position cannot be resumed (docs/DESIGN-unwind.md 2.5)")
	}
	var err error
	GoABIWalk(fn, func(stmt *IntStatement, expr *IntExpression) {
		if err != nil || expr.Op != "call" && expr.Op != "function" || expr.Callee == nil {
			return
		}
		name := expr.Callee.Name
		pos, note := GoABIPosition(stmt, expr)
		switch {
		case goABIJumpNames[name] || IsJumpIntrinsic(expr.Callee) && name != TryEnterSymbol:
			err = GoABIErrorf(pos, note, fn, "call of %q: setjmp, longjmp, the context functions and raw system calls are not available in a Go-ABI function (a Go stack moves, and a jump would skip frames the Go runtime tracks); not yet supported", name)
		}
	}, nil)
	return err
}

// checkGoABISignature: until nyanjit can return several results and take
// by-value aggregates in a Go entry (R3 stages 2 and 3), a go_abi function takes
// and returns scalars.
func checkGoABISignature(fn *IntFunction, target Target) error {
	for i, param := range fn.Params {
		if param.Typ.IsMemoryValue() {
			return GoABIErrorf(fn.GoABIPos, "", fn, "parameter %d (%s) is a record, complex or long double value: by-value aggregates in a Go-ABI signature are not yet supported (they need nyanjit's aggregate and multi-result Go ABI); pass a pointer", i+1, param.Typ.Name)
		}
		if param.Typ.IsVLA() {
			return GoABIErrorf(fn.GoABIPos, "", fn, "parameter %d has a variably modified type", i+1)
		}
	}
	if fn.Result.IsMemoryValue() {
		return GoABIErrorf(fn.GoABIPos, "", fn, "the result (%s) is a record, complex or long double value: by-value aggregates in a Go-ABI signature are not yet supported (they need nyanjit's aggregate and multi-result Go ABI); return through a pointer parameter", fn.Result.Name)
	}
	if limit := target.GoABIEntryArguments(); len(fn.Params) > limit {
		return GoABIErrorf(fn.GoABIPos, "", fn, "%d parameters; a Go-ABI entry takes at most %d on this host", len(fn.Params), limit)
	}
	return nil
}

// GoRuntimeName reports whether name is an operation of <nyancc/go.h> (the
// Go runtime that CompileProgram binds to its call-outs) and the name the
// user wrote: the header's macros hide the internal names.
func GoRuntimeName(name string) (string, bool) {
	if shown, ok := strings.CutPrefix(name, "__nyancc_go_"); ok {
		return "go_" + shown, true
	}
	for _, prefix := range []string{"go_chan_", "go_wg_", "go_mutex_", "go_once_", "go_timer_"} {
		if strings.HasPrefix(name, prefix) {
			return name, true
		}
	}
	switch name {
	case "go_now_ns", "go_yield":
		return name, true
	}
	return "", false
}
