package nyancc

import (
	"fmt"

	"github.com/moriyoshi/nyanjit"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// The Go emitters can inline helper calls into the caller's native body.
// Every call site gets its own parameters, automatic objects and labels.
type inlineAssembly struct {
	functions map[string]*frontend.IntFunction
	active    map[*frontend.IntFunction]bool
	err       error
}

type inlineFunction struct {
	definition *frontend.IntFunction
	lowerer    *intLowerer
}

type inlineReturn struct {
	direct bool
	result nyanjit.Value
	label  nyanjit.Label
	value  nyanjit.Var
}

func hasStraightLineReturn(statements []*frontend.IntStatement) bool {
	if len(statements) == 0 || statements[len(statements)-1].Op != "return" {
		return false
	}
	for _, stmt := range statements {
		if len(frontend.StatementExpressionBodies(stmt)) != 0 {
			return false
		}
	}
	for _, stmt := range statements[:len(statements)-1] {
		switch stmt.Op {
		case "decl", "empty", "expr", "vm_bounds":
		default:
			return false
		}
	}
	return true
}

func (l *intLowerer) reserveInlineCall(expr *frontend.IntExpression) {
	if l.inline.err != nil || l.inlined[expr] != nil || expr.Callee == nil {
		return
	}
	fn := l.inline.functions[l.targets[expr.Callee]]
	if fn == nil {
		return // an evaluated external call is rejected by Go assembly emission
	}
	if l.inline.active[fn] {
		l.inline.err = fmt.Errorf("Go assembly cannot inline recursive call to %s", fn.Name)
		return
	}
	if fn.HasCleanup || fn.Unwind || fn.Boundary {
		l.inline.err = fmt.Errorf("Go assembly cannot inline %s with a cleanup or defer scope", fn.Name)
		return
	}
	if fn.Variadic || fn.HasSetjmp || recordSignature(fn.Result, fn.Params) {
		l.inline.err = fmt.Errorf("Go assembly cannot inline %s with its call signature or setjmp", fn.Name)
		return
	}
	for _, local := range fn.Locals {
		if local.Typ.IsVLA() || local.AllocaList {
			l.inline.err = fmt.Errorf("Go assembly cannot inline %s with variable-length storage", fn.Name)
			return
		}
	}
	b := l.b
	child := &intLowerer{
		b: b, result: fn.Result, architecture: l.architecture,
		params: make([]objectSlot, len(fn.Params)), locals: make([]objectSlot, len(fn.Locals)),
		choices: make(map[*frontend.IntExpression]nyanjit.Var), bounds: make(map[*frontend.CArrayBound]stackArea),
		labels: make(map[string]nyanjit.Label), caseLabels: make(map[*frontend.IntStatement]nyanjit.Label),
		labelEntries: make(map[*frontend.IntStatement]bool),
		targets:      l.targets, objects: l.objects, stack: l.stack,
		fenvAccess: fn.FenvAccess, fenvRound: fn.FenvRound,
		inline: l.inline, inlineExit: &inlineReturn{},
	}
	exit := child.inlineExit
	// A single return can hand its value straight to the caller. A
	// synthetic jump and result variable would carry it across blocks
	// and can force a workspace even when the helper is straight-line.
	exit.direct = hasStraightLineReturn(fn.Statements)
	if !exit.direct {
		exit.label = b.NewLabel()
		if !fn.Result.IsVoid() {
			exit.value = b.Var(b.ConstBits(uint8(fn.Result.MachineBits()), 0))
		}
	}
	initial := make([]nyanjit.Value, len(fn.Params))
	for i, param := range fn.Params {
		child.params[i].directArgument = exit.direct
		initial[i] = b.ConstBits(uint8(param.Typ.MachineBits()), 0)
	}
	if l.inlined == nil {
		l.inlined = make(map[*frontend.IntExpression]*inlineFunction)
	}
	l.inlined[expr] = &inlineFunction{definition: fn, lowerer: child}
	l.inline.active[fn] = true
	child.prepareFunctionObjects(fn, initial)
	delete(l.inline.active, fn)
	l.stack = child.stack
}

func (l *intLowerer) inlineCall(expr *frontend.IntExpression, callee *inlineFunction) (nyanjit.Value, error) {
	child, fn := callee.lowerer, callee.definition
	args := make([]nyanjit.Value, len(expr.Arguments))
	for i, arg := range expr.Arguments {
		value, err := l.expression(arg)
		if err != nil {
			return nyanjit.Value{}, err
		}
		value, err = l.convertValue(value, arg.Typ, fn.Params[i].Typ)
		if err != nil {
			return nyanjit.Value{}, err
		}
		args[i] = value
	}
	child.stack = l.stack
	child.inlineArguments = args
	for i, arg := range args {
		slot := child.params[i]
		if !slot.directArgument {
			child.writeSlot(slot, arg)
		}
	}
	for _, param := range fn.Params {
		if err := child.evaluateBounds(param.Bounds); err != nil {
			return nyanjit.Value{}, err
		}
	}
	falls, err := child.statements(fn.Statements)
	if err != nil {
		return nyanjit.Value{}, fmt.Errorf("inline %s: %w", fn.Name, err)
	}
	if child.calls {
		return nyanjit.Value{}, fmt.Errorf("inlined function %s still needs a machine call", fn.Name)
	}
	l.stack = child.stack
	if child.inlineExit.direct {
		return child.inlineExit.result, nil
	}
	if falls {
		if fn.Result.IsVoid() {
			child.returnScalar(l.wordConst(0))
		} else {
			child.returnScalar(l.b.ConstBits(uint8(fn.Result.MachineBits()), 0))
		}
	}
	l.b.Bind(child.inlineExit.label)
	if fn.Result.IsVoid() {
		return l.wordConst(0), nil
	}
	return l.b.Get(child.inlineExit.value), nil
}

func (l *intLowerer) returnScalar(value nyanjit.Value) {
	if l.inlineExit == nil {
		l.unpinThread()
		l.b.Return(value)
		return
	}
	if l.inlineExit.direct {
		l.inlineExit.result = value
		return
	}
	if !l.result.IsVoid() {
		l.b.Set(l.inlineExit.value, value)
	}
	l.b.Jump(l.inlineExit.label)
}
