package frontend

// Registration of unwindable functions (docs/DESIGN-unwind.md, "Chain
// design"). A function that has clean-up scopes, defer statements, variably
// modified locals or a try frame, and can be left by a raise, pushes one
// record in its prologue and pops it on every normal exit. The compiler adds
// a landing pad that runs the clean-ups of the scopes that are active.

const (
	UnwindPushSymbol = "__nyancc_unwind_push"
	// unwindEnterSymbol is the prologue call of a function that may be entered
	// from outside the chain: it takes the return address.
	UnwindEnterSymbol = "__nyancc_unwind_enter"
	// unwindRangesSymbol names the table of code ranges the JIT hands to the
	// library (unwind_ranges.go).
	UnwindRangesSymbol = "__nyancc_code_ranges"
	UnwindPopSymbol    = "__nyancc_unwind_pop"
	UnwindNextSymbol   = "__nyancc_unwind_next"
	TryLinkSymbol      = "__nyancc_try_link"
	TryEnterSymbol     = "__nyancc_try_enter"
)

// Layout of struct __nyancc_rec in headers/stdunwind.h.
const (
	UnwindRecordSize   = 128
	UnwindRecordSelf   = 8
	UnwindRecordHeadp  = 32
	UnwindRecordResume = 48
	UnwindRecordState  = 72
	// Layout of struct __nyancc_try.
	UnwindTryResume = 32
)

// unwindAnalysis walks a function once.
type unwindAnalysis struct {
	actions   int  // clean-up and defer statements
	vlas      int  // VLA locals
	calls     bool // a call that is not the call of a clean-up statement
	hasTry    bool
	hasDefer  bool
	hasRecord bool
}

func analyzeUnwind(fn *IntFunction) unwindAnalysis {
	var a unwindAnalysis
	for _, local := range fn.Locals {
		if local.Typ.IsVLA() || local.AllocaList {
			a.vlas++
		}
	}
	var walk func(*IntStatement, bool)
	walk = func(stmt *IntStatement, inCleanup bool) {
		if stmt == nil {
			return
		}
		switch stmt.Op {
		case "cleanup":
			a.actions++
			inCleanup = true
		case "defer":
			a.actions++
			a.hasDefer = true
		}
		visit := func(e *IntExpression) {
			if e.Op != "call" {
				return
			}
			if e.Callee != nil && e.Callee.Name == TryEnterSymbol {
				a.hasTry = true
				return
			}
			if inCleanup || (e.Callee != nil && IsJumpIntrinsic(e.Callee)) {
				return
			}
			a.calls = true
		}
		for _, bound := range stmt.Bounds {
			WalkOwnExpression(bound.Expr, visit)
		}
		WalkOwnExpression(stmt.Expr, visit)
		WalkOwnExpression(stmt.Update, visit)
		for _, elem := range stmt.ArrayInit {
			WalkOwnExpression(elem.Expr, visit)
		}
		for _, body := range StatementExpressionBodies(stmt) {
			walk(body, inCleanup)
		}
		for _, child := range stmt.Statements {
			walk(child, inCleanup)
		}
		walk(stmt.ThenBranch, inCleanup)
		walk(stmt.ElseBranch, inCleanup)
	}
	for _, stmt := range fn.Statements {
		walk(stmt, false)
	}
	return a
}

// registers reports whether a function with this shape needs a record. A
// scope whose active ranges contain no calls registers nothing, except that
// two clean-ups can still be separated by one that raises on a normal exit.
func (a unwindAnalysis) registers() bool {
	switch {
	case a.hasTry:
		return true
	case a.actions+a.vlas == 0:
		return false
	case a.calls:
		return true
	}
	return a.actions >= 2
}

// planUnwind decides registration for a parsed function and gives the unit
// the declarations of the runtime helpers the lowering calls. The helpers
// are referenced by statements of op "unwindref" that are never lowered; they
// make the symbol resolution pass (and the selection of the bundled library)
// see the references.
func (p *intParser) planUnwind(unit *IntTranslationUnit, fn *IntFunction) {
	a := analyzeUnwind(fn)
	fn.PlainScopes = a.actions == 0 && !a.hasTry
	if !a.registers() {
		return
	}
	fn.Unwind = true
	fn.HasTry = a.hasTry
	fn.Persist = a.hasDefer
	pos := SourcePosition{}
	if len(fn.Statements) != 0 {
		pos = fn.Statements[0].Pos
	}
	voidPointer := p.target.PointerTo(TargetVoid)
	constChar := TargetPlainChar(p.target)
	constChar.Qual = CConst
	names := p.target.PointerTo(constChar)
	helpers := []struct {
		name   string
		result CType
		params []CType
	}{
		{UnwindPushSymbol, p.target.ULong(), []CType{voidPointer, names, p.target.ULong()}},
		{UnwindEnterSymbol, p.target.ULong(), []CType{voidPointer, names, p.target.ULong(), p.target.ULong()}},
		{UnwindPopSymbol, TargetVoid, []CType{voidPointer}},
		{UnwindNextSymbol, TargetVoid, []CType{voidPointer}},
	}
	if a.hasTry {
		helpers = append(helpers, struct {
			name   string
			result CType
			params []CType
		}{TryLinkSymbol, p.target.ULong(), []CType{voidPointer, voidPointer}})
	}
	var refs []*IntStatement
	units := make([]uint64, 0, len(fn.Name)+1)
	for i := 0; i < len(fn.Name); i++ {
		units = append(units, uint64(fn.Name[i]))
	}
	units = append(units, 0)
	nameType, err := ArrayOf(TargetPlainChar(p.target), len(units))
	if err == nil {
		fn.UnwindName = &IntExpression{Op: "string", Typ: nameType, StringUnits: units}
	}
	for _, h := range helpers {
		decl := p.linkedFunctions[h.name]
		if decl == nil {
			decl = &IntFunctionDecl{Name: h.name, Pos: pos, Result: h.result, Params: h.params, Noreturn: h.name == UnwindNextSymbol}
			p.linkedFunctions[h.name] = decl
			unit.Declarations = append(unit.Declarations, decl)
		}
		call := &IntExpression{Op: "call", Typ: decl.Result, Callee: decl, DirectCall: true}
		if h.name == UnwindPushSymbol && fn.UnwindName != nil {
			call.Arguments = []*IntExpression{fn.UnwindName}
		}
		refs = append(refs, &IntStatement{Op: "unwindref", Pos: pos, Expr: call})
	}
	fn.Statements = append(refs, fn.Statements...)
}

// IsUnwindRuntimeName reports whether a call to the function shows that the
// program raises or registers scopes.
func IsUnwindRuntimeName(name string) bool {
	switch name {
	case UnwindPushSymbol, UnwindEnterSymbol, UnwindPopSymbol, UnwindNextSymbol, TryLinkSymbol, TryEnterSymbol, "__nyancc_raise", "__nyancc_reraise":
		return true
	}
	return false
}

// newUnwindNameObject makes the name of a function as a private data object,
// for a boundary record decided at link time (after strings were
// materialized).
func newUnwindNameObject(name string) (*IntExpression, *IntObjectDecl) {
	units := make([]uint64, 0, len(name)+1)
	for i := 0; i < len(name); i++ {
		units = append(units, uint64(name[i]))
	}
	units = append(units, 0)
	typ, err := ArrayOf(targetChar, len(units))
	if err != nil {
		return nil, nil
	}
	init := make([]CInitElement, len(units))
	for i, value := range units {
		init[i] = CInitElement{Offset: i, Typ: targetChar, Expr: &IntExpression{Op: "literal", Typ: targetChar, Literal: value}}
	}
	obj := &IntObjectDecl{Name: "$unwind.name." + name, Typ: typ, Internal: true, ArrayInit: init}
	return &IntExpression{Op: "object", Typ: typ, Object: obj}, obj
}
