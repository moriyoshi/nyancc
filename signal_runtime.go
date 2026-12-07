package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"strings"
)

// Compiler half of the run-time async-signal-safety guard (docs/DESIGN-unwind.md
// 2.4). The compile-time check (signal_safety.go) follows direct calls from the
// handlers it can see. What it cannot see is code a handler reaches through a
// pointer, and a handler it does not recognise (a function pointer passed to
// a wrapper that calls signal). Every function whose address is taken may be
// one of those, so in a program that uses signal handlers at all:
//
//   - a function whose address is taken, and the functions it reaches by
//     direct calls, check the thread's handler depth before each call to a
//     function that is not async-signal-safe (__nyancc_asu_check, which costs
//     one load and a branch while no handler is running anywhere);
//   - a call through a pointer, in those functions and in the functions a
//     handler reaches, is preceded by a check of the target against the
//     table of the not-safe functions whose address the program takes
//     (__nyancc_asu_target), when there are any;
//   - a function the program defines and declares [[nyancc::async_signal_unsafe]]
//     whose address is taken checks in its prologue.
//
// A program that does not use signal handlers is left as it is, and so is
// every function that can neither be reached through a pointer nor by a
// handler.

// asuPrologue is the name of the statement kind of a check inserted at the
// start of a function.
type asuInstrumenter struct {
	a     *signalAnalysis
	arch  string
	decls map[*frontend.IntTranslationUnit]map[string]*frontend.IntFunctionDecl
	names map[*frontend.IntTranslationUnit]map[string]*frontend.IntObjectDecl
	// addrNodes are the funcaddr expressions of functions not defined by the
	// program that are not async-signal-safe, one per function.
	taken      map[string]*frontend.IntExpression
	takenOrder []string
	checks     int
	targets    int
	tables     map[*frontend.IntTranslationUnit]*asuTable
	// done: expressions already rewritten (an expression can be reachable
	// from two places of the tree).
	done map[*frontend.IntExpression]bool
}

func (a *signalAnalysis) constCharPointer() frontend.CType {
	c := frontend.TargetPlainChar(frontend.TargetFor(a.arch))
	c.Qual = frontend.CConst
	return frontend.TargetFor(a.arch).PointerTo(c)
}

func (in *asuInstrumenter) declare(unit *frontend.IntTranslationUnit, name string, result frontend.CType, params []frontend.CType) *frontend.IntFunctionDecl {
	if in.decls[unit] == nil {
		in.decls[unit] = make(map[string]*frontend.IntFunctionDecl)
	}
	if d := in.decls[unit][name]; d != nil {
		return d
	}
	for _, d := range unit.Declarations {
		if d.Name == name && !d.Internal {
			in.decls[unit][name] = d
			return d
		}
	}
	d := &frontend.IntFunctionDecl{Name: name, Result: result, Params: params}
	unit.Declarations = append(unit.Declarations, d)
	in.decls[unit][name] = d
	return d
}

// nameArgument makes the argument of a check: the function's name as a
// private string object of the unit.
func (in *asuInstrumenter) nameArgument(unit *frontend.IntTranslationUnit, name string) *frontend.IntExpression {
	if in.names[unit] == nil {
		in.names[unit] = make(map[string]*frontend.IntObjectDecl)
	}
	obj := in.names[unit][name]
	if obj == nil {
		units := make([]uint64, 0, len(name)+1)
		for i := 0; i < len(name); i++ {
			units = append(units, uint64(name[i]))
		}
		units = append(units, 0)
		char := frontend.TargetPlainChar(frontend.TargetFor(in.arch))
		typ, err := frontend.ArrayOf(char, len(units))
		if err != nil {
			return nil
		}
		init := make([]frontend.CInitElement, len(units))
		for i, value := range units {
			init[i] = frontend.CInitElement{Offset: i, Typ: char, Expr: &frontend.IntExpression{Op: "literal", Typ: char, Literal: value}}
		}
		obj = &frontend.IntObjectDecl{Name: "$asu.name." + name, Typ: typ, Internal: true, ArrayInit: init}
		unit.Objects = append(unit.Objects, obj)
		in.names[unit][name] = obj
	}
	return &frontend.IntExpression{Op: "decay", Typ: in.a.constCharPointer(), Left: &frontend.IntExpression{Op: "object", Typ: obj.Typ, Object: obj}}
}

func (in *asuInstrumenter) checkCall(unit *frontend.IntTranslationUnit, name string) *frontend.IntExpression {
	decl := in.declare(unit, asuCheckSymbol, frontend.TargetVoid, []frontend.CType{in.a.constCharPointer()})
	arg := in.nameArgument(unit, name)
	if arg == nil {
		return nil
	}
	return &frontend.IntExpression{Op: "call", Typ: frontend.TargetVoid, Callee: decl, DirectCall: true, Arguments: []*frontend.IntExpression{arg}}
}

// guardCall puts a check in front of a direct call, in place: the call node
// becomes (check, call).
func (in *asuInstrumenter) guardCall(f *signalFunction, e *frontend.IntExpression) {
	if in.done[e] || e.Op != "call" || e.Callee == nil {
		return
	}
	in.done[e] = true
	name := e.Callee.Name
	name = strings.TrimPrefix(name, "__nyanccsafe_")
	chk := in.checkCall(f.unit, name)
	if chk == nil {
		return
	}
	orig := *e
	*e = frontend.IntExpression{Op: ",", Typ: orig.Typ, Left: chk, Right: &orig}
	in.checks++
}

// guardIndirect puts the check of the table in front of the target of a call
// through a pointer. The table is the unit's own (a unit is linked on its own
// in -emit-object output, and the library keeps no program-wide table).
func (in *asuInstrumenter) guardIndirect(f *signalFunction, e *frontend.IntExpression) {
	if in.done[e] || e.Op != "call" || e.Callee != nil || e.Left == nil {
		return
	}
	in.done[e] = true
	ptr := frontend.TargetFor(in.arch).PointerTo
	voidPointer := ptr(frontend.TargetVoid)
	table, names, count := in.unitTable(f.unit)
	ulong := frontend.TargetFor(in.arch).Integer(frontend.ScalarLong, true)
	decl := in.declare(f.unit, asuTargetSymbol, voidPointer, []frontend.CType{voidPointer, ptr(voidPointer), in.a.constCharPointer(), ulong})
	target := e.Left
	address := func(obj *frontend.IntObjectDecl, typ frontend.CType) *frontend.IntExpression {
		return &frontend.IntExpression{Op: "decay", Typ: typ, Left: &frontend.IntExpression{Op: "object", Typ: obj.Typ, Object: obj}}
	}
	arg := &frontend.IntExpression{Op: "cast", Typ: voidPointer, Left: target}
	call := &frontend.IntExpression{Op: "call", Typ: voidPointer, Callee: decl, DirectCall: true, Arguments: []*frontend.IntExpression{
		arg, address(table, ptr(voidPointer)), address(names, in.a.constCharPointer()),
		{Op: "literal", Typ: ulong, Literal: uint64(count)},
	}}
	e.Left = &frontend.IntExpression{Op: "cast", Typ: target.Typ, Left: call}
	in.targets++
}

// prologue inserts a check at the start of a function that must not run in a
// handler.
func (in *asuInstrumenter) prologue(f *signalFunction) {
	chk := in.checkCall(f.unit, f.decl.Name)
	if chk == nil {
		return
	}
	pos := f.decl.Pos
	f.fn.Statements = append([]*frontend.IntStatement{{Op: "expr", Pos: pos, Expr: chk}}, f.fn.Statements...)
	in.checks++
}

// instrumentable reports whether a call to the function gets a check.
func instrumentableCall(decl *frontend.IntFunctionDecl) bool {
	switch decl.Name {
	case "longjmp", "_longjmp", frontend.SetjmpSymbol:
		return false // library/setjmp.c checks the jump itself
	}
	return !strings.HasPrefix(decl.Name, "__nyancc_") && !frontend.IsJumpIntrinsic(decl)
}

// instrument inserts the run-time checks.
func (a *signalAnalysis) instrument() {
	in := &asuInstrumenter{
		a: a, arch: a.arch,
		decls:  make(map[*frontend.IntTranslationUnit]map[string]*frontend.IntFunctionDecl),
		names:  make(map[*frontend.IntTranslationUnit]map[string]*frontend.IntObjectDecl),
		taken:  make(map[string]*frontend.IntExpression),
		done:   make(map[*frontend.IntExpression]bool),
		tables: make(map[*frontend.IntTranslationUnit]*asuTable),
	}
	// The functions whose address the program takes.
	addressTaken := make(map[*signalFunction]bool)
	for _, unit := range a.units {
		frontend.WalkUnitExpressions(unit, func(e *frontend.IntExpression) {
			if e.Op != "funcaddr" || e.Left == nil || e.Left.Op != "function" || e.Left.Callee == nil {
				return
			}
			decl := e.Left.Callee
			if f := a.definition(decl); f != nil {
				addressTaken[f] = true
				return
			}
			if verdict, _ := a.classify(decl); verdict == signalUnsafe && !strings.HasPrefix(decl.Name, "__nyancc_") && instrumentableCall(decl) {
				if _, ok := in.taken[decl.Name]; !ok {
					in.taken[decl.Name] = e
					in.takenOrder = append(in.takenOrder, decl.Name)
				}
			}
		})
	}
	for _, f := range a.order {
		if f.decl.Signal.Handler != nil || a.attributesOf(f.decl).Handler != nil {
			addressTaken[f] = true
		}
	}
	// What can run in a handler without the compiler seeing it: functions
	// reached by direct calls from an address-taken function, plus the
	// functions a handler reaches (for their calls through pointers).
	reach := make(map[*signalFunction]bool)
	var visit func(*signalFunction)
	visit = func(f *signalFunction) {
		if reach[f] {
			return
		}
		reach[f] = true
		a.scan(f)
		for _, c := range f.calls {
			if verdict, _ := a.classify(c.callee); verdict == signalDescend {
				visit(a.definition(c.callee))
			}
		}
	}
	for _, f := range a.order {
		if addressTaken[f] {
			visit(f)
		}
	}
	for f := range a.reach {
		visit(f)
	}
	for _, f := range a.order {
		if !reach[f] {
			continue
		}
		if attrs := a.attributesOf(f.decl); attrs.Unsafe != nil && addressTaken[f] {
			in.prologue(f)
		}
		if a.reach[f] {
			// Verified to have no unsafe direct call: only the pointers.
		} else {
			for _, c := range f.calls {
				if verdict, _ := a.classify(c.callee); verdict == signalUnsafe && instrumentableCall(c.callee) {
					in.guardCall(f, c.expr)
				}
			}
		}
		if len(in.takenOrder) != 0 {
			for _, c := range f.indirect {
				in.guardIndirect(f, c.expr)
			}
		}
	}
}

// unitTable gives a unit its copy of the table of the functions that are not
// async-signal-safe and whose address the program takes: one entry per
// function, a NUL-separated list of their names, and their number. The unit
// gets its own declarations of the functions (external, no definition) and
// private objects.
func (in *asuInstrumenter) unitTable(unit *frontend.IntTranslationUnit) (table, names *frontend.IntObjectDecl, count int) {
	if t := in.tables[unit]; t != nil {
		return t.table, t.names, len(in.takenOrder)
	}
	ptr := frontend.TargetFor(in.arch).PointerTo
	voidPointer := ptr(frontend.TargetVoid)
	n := len(in.takenOrder)
	tableType, err := frontend.ArrayOf(voidPointer, max(n, 1))
	if err != nil {
		panic(err)
	}
	table = &frontend.IntObjectDecl{Name: "$asu.table", Typ: tableType, Internal: true}
	var list []byte
	for i, name := range in.takenOrder {
		orig := in.taken[name]
		decl := orig.Left.Callee
		copyDecl := &frontend.IntFunctionDecl{Name: decl.Name, Pos: decl.Pos, Result: decl.Result, Params: decl.Params, Variadic: decl.Variadic, Noreturn: decl.Noreturn}
		unit.Declarations = append(unit.Declarations, copyDecl)
		inner := *orig.Left
		inner.Callee = copyDecl
		address := *orig
		address.Left = &inner
		table.ArrayInit = append(table.ArrayInit, frontend.CInitElement{
			Offset: i * voidPointer.Size(), Typ: voidPointer,
			Expr: &frontend.IntExpression{Op: "cast", Typ: voidPointer, Left: &address},
		})
		list = append(list, strings.TrimPrefix(name, "__nyanccsafe_")...)
		list = append(list, 0)
	}
	if n == 0 {
		table.ArrayInit = []frontend.CInitElement{{Offset: 0, Typ: voidPointer, Expr: &frontend.IntExpression{Op: "cast", Typ: voidPointer, Left: &frontend.IntExpression{Op: "literal", Typ: frontend.TargetLong, Literal: 0}}}}
		list = append(list, 0)
	}
	char := frontend.TargetPlainChar(frontend.TargetFor(in.arch))
	namesType, err := frontend.ArrayOf(char, len(list))
	if err != nil {
		panic(err)
	}
	names = &frontend.IntObjectDecl{Name: "$asu.names", Typ: namesType, Internal: true}
	for i, b := range list {
		names.ArrayInit = append(names.ArrayInit, frontend.CInitElement{Offset: i, Typ: char, Expr: &frontend.IntExpression{Op: "literal", Typ: char, Literal: uint64(b)}})
	}
	unit.Objects = append(unit.Objects, table, names)
	in.tables[unit] = &asuTable{table: table, names: names}
	return table, names, n
}

type asuTable struct{ table, names *frontend.IntObjectDecl }
