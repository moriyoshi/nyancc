package frontend

// raise, try and catch in go_abi functions: the status form
// (docs/DESIGN-unwind.md 2.5, docs/STUDY-go-abi.md "Step 8").
//
// A goroutine stack moves, so a go_abi frame cannot take part in the chain of
// stack records that C-ABI functions use. Instead a go_abi function that can
// raise or catch (needsCtx) takes a hidden last parameter, a pointer to a
// context block in C memory (layout: library/unwind.c, struct go_ctx):
//
//	status, handlers, target, match   words
//	tag, name, size, unwinding        the exception in flight
//	payload[256]                      its payload
//	entries[32]                       one per active try statement: mode, tags
//
// raise calls __nyancc_go_raise, which does phase one on the entries (no
// clean-up has run, an exception no try catches stops the program where it was
// raised), sets status and names the target entry. The function then jumps
// to its exit ladder: one label per scope action, which runs the action and
// goes on to the enclosing one, ending in a return with the status still set.
// After each call to a go_abi function that may unwind the caller reads the
// status and jumps to the ladder of its current scope. A ladder step that is
// the leave action of a try statement first asks whether it is the target; if
// so it enters the handler by jumping back into the try statement's condition
// with the result 1, as the checkpoint form returns twice.
//
// The status lives in the context word (the memory-cell variant). Moving it to
// a second result word (nyanjit R3 stage 3) changes only statusLoad, statusCall
// and the places that pass ctx: see docs/STUDY-go-abi.md.

import (
	"strings"
)

// planGoABIUnwind runs at the end of the parse of a go_abi function. It
// records what the function does with exceptions and, like planUnwind, gives
// the unit the declarations of the runtime helpers the lowering calls, with
// statements that make the linker see the references.
func (p *intParser) planGoABIUnwind(unit *IntTranslationUnit, fn *IntFunction) {
	walkIntFunctionStatements(fn, func(e *IntExpression) {
		if e.Op != "call" || e.Callee == nil {
			return
		}
		switch e.Callee.Name {
		case "__nyancc_raise", "__nyancc_reraise":
			fn.goABIRaises = true
		case TryEnterSymbol:
			fn.goABITry = true
		}
	})
	if !fn.goABIRaises && !fn.goABITry {
		return
	}
	pos := fn.GoABIPos
	voidPointer := p.target.PointerTo(TargetVoid)
	constChar := TargetPlainChar(p.target)
	constChar.Qual = CConst
	names := p.target.PointerTo(constChar)
	helpers := []struct {
		name   string
		result CType
		params []CType
	}{
		{"__nyancc_go_raise", TargetVoid, []CType{voidPointer, voidPointer, names, voidPointer, p.target.SizeType()}},
		{"__nyancc_go_reraise", TargetVoid, []CType{voidPointer}},
		{"__nyancc_go_ctx_done", TargetVoid, []CType{voidPointer}},
		{"__nyancc_go_try_overflow", TargetVoid, nil},
		{"__nyancc_go_try_nomatch", TargetVoid, nil},
	}
	var refs []*IntStatement
	for _, h := range helpers {
		decl := p.linkedFunctions[h.name]
		if decl == nil {
			decl = &IntFunctionDecl{Name: h.name, Pos: pos, Result: h.result, Params: h.params, Noreturn: h.name == "__nyancc_go_try_overflow" || h.name == "__nyancc_go_try_nomatch"}
			p.linkedFunctions[h.name] = decl
			unit.Declarations = append(unit.Declarations, decl)
		}
		call := &IntExpression{Op: "call", Typ: decl.Result, Callee: decl, DirectCall: true}
		refs = append(refs, &IntStatement{Op: "unwindref", Pos: pos, Expr: call})
	}
	fn.Statements = append(refs, fn.Statements...)
}

// walkIntFunctionStatements visits every expression of a function.
func walkIntFunctionStatements(fn *IntFunction, visit func(*IntExpression)) {
	GoABIWalk(fn, func(_ *IntStatement, e *IntExpression) { visit(e) }, nil)
}

// analyzeGoABIUnwind decides, over the whole program, which go_abi functions
// need a context (they raise, try, or call one that does) and which may leave
// with a status (they raise or call one that may). The result is stored on the
// definitions and on every declaration of the same symbol, so callers in other
// translation units see it.
func analyzeGoABIUnwind(program *LinkedIntProgram, functions []*IntFunction) error {
	bySymbol := make(map[string]*IntFunction)
	for _, fn := range functions {
		for decl, symbol := range program.Targets {
			if decl.Definition == fn {
				bySymbol[symbol] = fn
			}
		}
	}
	// The gate: nyancc C functions a go_abi function calls may raise into its
	// try statements. Library helpers (names __nyancc_) never do.
	defined := make(map[string]bool)
	for decl, symbol := range program.Targets {
		if decl.Definition != nil && !decl.Definition.Library && !decl.Definition.GoABI && !strings.HasPrefix(decl.Name, "__nyancc_") {
			defined[symbol] = true
		}
		if decl.Name == "__nyancc_xcall" && decl.Definition != nil {
			program.GoXcall = true
		}
	}
	callees := make(map[*IntFunction][]*IntFunction)
	for _, fn := range functions {
		if program.GoXcall {
			GoABIWalk(fn, func(_ *IntStatement, e *IntExpression) {
				if e.Op != "call" || e.DirectCall && e.Callee != nil && (e.Callee.GoABI || e.Callee.GoCallout != nil || IsJumpIntrinsic(e.Callee)) {
					return
				}
				if TakesFrameAddress(e) {
					return
				}
				if !e.DirectCall || e.Callee != nil && defined[program.Targets[e.Callee]] {
					fn.GoABIChain = true
				}
			}, nil)
		}
		GoABIWalk(fn, func(_ *IntStatement, e *IntExpression) {
			if e.Op == "call" && e.DirectCall && e.Callee != nil && e.Callee.GoABI {
				if callee := bySymbol[program.Targets[e.Callee]]; callee != nil {
					callees[fn] = append(callees[fn], callee)
				}
			}
		}, nil)
		fn.GoABICtx = fn.goABIRaises || fn.goABITry || fn.GoABIChain
		fn.goABIMayUnwind = fn.goABIRaises || fn.GoABIChain
	}
	for changed := true; changed; {
		changed = false
		for _, fn := range functions {
			for _, callee := range callees[fn] {
				if callee.GoABICtx && !fn.GoABICtx {
					fn.GoABICtx, changed = true, true
				}
				if callee.goABIMayUnwind && !fn.goABIMayUnwind {
					fn.goABIMayUnwind, changed = true, true
				}
			}
		}
	}
	for decl, symbol := range program.Targets {
		if fn := bySymbol[symbol]; fn != nil {
			decl.GoABICtx, decl.GoABIMayUnwind = fn.GoABICtx, fn.goABIMayUnwind
		}
		decl.ChainCallee = program.GoXcall && defined[symbol]
	}
	for _, fn := range functions {
		if !fn.GoABICtx {
			continue
		}
		if !GoABISplit {
			return GoABIErrorf(fn.GoABIPos, "", fn, "try, raise and calls to functions that raise need Go's split prologue (a context call to its own body): build with Go 1.27 (this build has the older managed frames)")
		}
		if limit := program.Target.GoABIEntryArguments() - 1; len(fn.Params) > limit {
			return GoABIErrorf(fn.GoABIPos, "", fn, "%d parameters; a go_abi function that can raise takes a hidden context parameter, so at most %d on this host", len(fn.Params), limit)
		}
	}
	return nil
}

// TakesFrameAddress reports whether a call passes the address of an automatic
// object of the caller. Such a call cannot go through the gate: the argument
// block of an adapter would hold the frame address as a value, which a go_abi
// frame may not do (docs/STUDY-go-abi.md step 7). It is a direct call, and its
// callee is a boundary: a raise that leaves it stops the program.
func TakesFrameAddress(call *IntExpression) bool {
	found := false
	for _, arg := range call.Arguments {
		WalkExpression(arg, func(e *IntExpression) {
			if e.Op != "addr" && e.Op != "decay" {
				return
			}
			for r := e.Left; r != nil; r = r.Left {
				if r.Op == "local" || r.Op == "parameter" || r.Op == "compound_literal" {
					found = true
					return
				}
				if r.Op != "member" {
					return
				}
			}
		})
	}
	return found
}
