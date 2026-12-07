package nyancc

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
	"fmt"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/ir"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// Layout of struct go_ctx and struct __nyancc_try (library/unwind.c, stdunwind.h).
const (
	goCtxStatus    = 0
	goCtxHandlers  = 8
	goCtxTarget    = 16
	goCtxMatch     = 24
	goCtxUnwinding = 56
	goCtxPayload   = 64
	goCtxEntries   = 320
	goCtxEntrySize = 80
	goCtxEntryMax  = 32
	goCtxBytes     = goCtxEntries + goCtxEntrySize*goCtxEntryMax

	goTryMode    = 64
	goTrySlot    = 72
	goTryNtags   = 88
	goTryMatch   = 96
	goTryCursor  = 104
	goTryHandled = 112
	goTryOnce    = 120
	goTryPayload = 128
	goTryTags    = 136
)

const goABICtxSuffix = "$st"

// goTry is what the lowering remembers of one try statement's frame object.
type goTry struct{ landing nyanjit.Label }

// statusLoad reads the status of the exception in flight. This and statusCall
// are the only places that know the status is a word of the context block.
func (l *intLowerer) statusLoad() nyanjit.Value {
	return l.b.Load64(l.ctx)
}

// statusBranch jumps to the exit ladder of the current scope when the status is set.
func (l *intLowerer) statusBranch() {
	b := l.b
	b.Branch(b.Compare(l.statusLoad(), ir.BranchNotEqual, b.ConstBits(64, 0)), l.ladderLabel(l.curNode))
}

// ctxField is the address of a word of the context block.
func (l *intLowerer) ctxField(offset int) nyanjit.Value {
	return l.offsetAddress(l.ctx, offset)
}

func (l *intLowerer) ladderLabel(node int) nyanjit.Label {
	if label, ok := l.ladders[node]; ok {
		return label
	}
	label := l.b.NewLabel()
	l.ladders[node] = label
	return label
}

// frameLocal finds the local of a try frame object in an argument.
func frameLocal(e *frontend.IntExpression) (int, bool) {
	for e != nil && e.Op == "cast" {
		e = e.Left
	}
	if e != nil && e.Op == "addr" && e.Left != nil && e.Left.Op == "local" {
		return e.Left.Local, true
	}
	return 0, false
}

func (l *intLowerer) goHelper(name string, args ...nyanjit.Value) (nyanjit.Value, error) {
	decl := l.helperDecl(name)
	if decl == nil {
		return nyanjit.Value{}, fmt.Errorf("the unwind runtime does not declare %s", name)
	}
	address, err := l.functionAddress(decl)
	if err != nil {
		return nyanjit.Value{}, err
	}
	l.calls = true
	return l.b.CallC(address, args...), nil
}

// goUnwindCall lowers the calls that the try, raise and reraise macros make,
// in a go_abi function. handled is false for any other call.
func (l *intLowerer) goUnwindCall(expr *frontend.IntExpression) (value nyanjit.Value, handled bool, err error) {
	if !expr.DirectCall || expr.Callee == nil || expr.Callee.Definition != nil && !expr.Callee.Definition.Library {
		return nyanjit.Value{}, false, nil
	}
	switch expr.Callee.Name {
	case "__nyancc_raise", "__nyancc_reraise", "__nyancc_try_leave", "__nyancc_try_nomatch", frontend.TryEnterSymbol:
	default:
		return nyanjit.Value{}, false, nil
	}
	if !l.hasCtx {
		return nyanjit.Value{}, true, frontend.GoABIErrorf(expr.Site.Position(), expr.Site.Note(), l.function, "%s has no context (internal)", expr.Callee.Name)
	}
	switch expr.Callee.Name {
	case "__nyancc_raise":
		args := make([]nyanjit.Value, len(expr.Arguments))
		for i, arg := range expr.Arguments {
			if args[i], err = l.expression(arg); err != nil {
				return value, true, err
			}
		}
		if len(args) != 4 {
			return value, true, fmt.Errorf("__nyancc_raise: unexpected declaration")
		}
		if _, err = l.goHelper("__nyancc_go_raise", append([]nyanjit.Value{l.ctx}, args...)...); err != nil {
			return value, true, err
		}
		l.raiseExit()
		return l.wordConst(0), true, nil
	case "__nyancc_reraise":
		if _, err = l.goHelper("__nyancc_go_reraise", l.ctx); err != nil {
			return value, true, err
		}
		l.raiseExit()
		return l.wordConst(0), true, nil
	case "__nyancc_try_nomatch":
		if _, err = l.goHelper("__nyancc_go_try_nomatch"); err != nil {
			return value, true, err
		}
		return l.wordConst(0), true, nil
	case "__nyancc_try_leave":
		local, ok := frameLocal(expr.Arguments[0])
		if !ok {
			return value, true, fmt.Errorf("__nyancc_try_leave: the try frame is not a local object")
		}
		l.goTryLeave(local)
		return l.wordConst(0), true, nil
	default:
		local, ok := frameLocal(expr.Arguments[0])
		if !ok {
			return value, true, fmt.Errorf("__nyancc_try_enter: the try frame is not a local object")
		}
		value, err = l.goTryEnter(expr, local)
		return value, true, err
	}
}

// raiseExit leaves the code after a raise: the status is set, so go to the
// ladder. Whatever follows is unreachable.
func (l *intLowerer) raiseExit() {
	l.b.Jump(l.ladderLabel(l.curNode))
	l.b.Bind(l.b.NewLabel())
}

func (l *intLowerer) tryFrame(local int) nyanjit.Value {
	return l.stackAddress(l.locals[local].area)
}

func (l *intLowerer) tryEntry(index nyanjit.Value) nyanjit.Value {
	b := l.b
	return b.Add(l.ctxField(goCtxEntries), b.Mul(index, b.ConstBits(64, goCtxEntrySize)))
}

// goTryEnter registers the try statement's clauses in the context and
// returns 0; the landing label is where the handler is entered with 1.
func (l *intLowerer) goTryEnter(expr *frontend.IntExpression, local int) (nyanjit.Value, error) {
	b := l.b
	result, ok := l.choices[expr]
	if !ok {
		return nyanjit.Value{}, fmt.Errorf("__nyancc_try_enter: no result variable")
	}
	bits := uint8(expr.Typ.MachineBits())
	info := &goTry{landing: b.NewLabel()}
	l.tries[local] = info
	index := b.Load64(l.ctxField(goCtxHandlers))
	over, fits := b.NewLabel(), b.NewLabel()
	b.Branch(b.Compare(index, ir.BranchAboveEqual, b.ConstBits(64, goCtxEntryMax)), over)
	b.Jump(fits)
	b.Bind(over)
	if _, err := l.goHelper("__nyancc_go_try_overflow"); err != nil {
		return nyanjit.Value{}, err
	}
	b.Jump(fits)
	b.Bind(fits)
	index = b.Load64(l.ctxField(goCtxHandlers))
	entry := l.tryEntry(index)
	b.Store64(entry, b.ConstBits(64, 1))
	b.Store64(l.offsetAddress(entry, 8), b.Load64(l.offsetAddress(l.tryFrame(local), goTryNtags)))
	for i := 0; i < 8; i++ {
		b.Store64(l.offsetAddress(entry, 16+8*i), b.Load64(l.offsetAddress(l.tryFrame(local), goTryTags+8*i)))
	}
	b.Store64(l.ctxField(goCtxHandlers), b.Add(index, b.ConstBits(64, 1)))
	b.Store64(l.offsetAddress(l.tryFrame(local), goTrySlot), index)
	b.Store64(l.offsetAddress(l.tryFrame(local), goTryMode), b.ConstBits(64, 1))
	cont := b.NewLabel()
	b.Set(result, b.ConstBits(bits, 0))
	b.Jump(cont)
	b.Bind(info.landing)
	b.Set(result, b.ConstBits(bits, 1))
	b.Jump(cont)
	b.Bind(cont)
	return b.Get(result), nil
}

// goTryLeave pops the try statement's entry, if it was entered.
func (l *intLowerer) goTryLeave(local int) {
	b := l.b
	done := b.NewLabel()
	b.Branch(b.IsZero(b.Load64(l.offsetAddress(l.tryFrame(local), goTryMode))), done)
	index := b.Load64(l.offsetAddress(l.tryFrame(local), goTrySlot))
	b.Store64(l.tryEntry(index), b.ConstBits(64, 0))
	b.Store64(l.ctxField(goCtxHandlers), index)
	b.Store64(l.offsetAddress(l.tryFrame(local), goTryMode), b.ConstBits(64, 0))
	b.Jump(done)
	b.Bind(done)
}

// goTryLanding is the first step of the ladder at a try statement's leave
// action: when this try statement is the target of the exception in flight,
// enter its handler.
func (l *intLowerer) goTryLanding(local int) {
	info := l.tries[local]
	if info == nil {
		return
	}
	b := l.b
	skip := b.NewLabel()
	b.Branch(b.IsZero(l.statusLoad()), skip)
	slot := b.Load64(l.offsetAddress(l.tryFrame(local), goTrySlot))
	b.Branch(b.Compare(b.Load64(l.ctxField(goCtxTarget)), ir.BranchNotEqual, slot), skip)
	b.Branch(b.Compare(b.Load64(l.offsetAddress(l.tryFrame(local), goTryMode)), ir.BranchNotEqual, b.ConstBits(64, 1)), skip)
	frame := func(offset int) nyanjit.Value { return l.offsetAddress(l.tryFrame(local), offset) }
	b.Store64(frame(goTryMode), b.ConstBits(64, 2))
	b.Store64(l.tryEntry(slot), b.ConstBits(64, 2))
	b.Store64(frame(goTryMatch), b.Load64(l.ctxField(goCtxMatch)))
	b.Store64(frame(goTryCursor), b.ConstBits(64, 0))
	b.Store64(frame(goTryHandled), b.ConstBits(64, 0))
	b.Store64(frame(goTryOnce), b.ConstBits(64, 0))
	b.Store64(frame(goTryPayload), l.ctxField(goCtxPayload))
	b.Store64(l.ctxField(goCtxStatus), b.ConstBits(64, 0))
	b.Jump(info.landing)
	b.Bind(skip)
}

// emitLadders emits the exit ladder of every scope node a status edge asked
// for, newest scope first, and the root that returns with the status set.
func (l *intLowerer) emitLadders() error {
	b := l.b
	done := make(map[int]bool)
	for {
		node := -1
		for n := range l.ladders {
			if !done[n] && n > node {
				node = n
			}
		}
		if node < 0 {
			return nil
		}
		done[node] = true
		b.Bind(l.ladders[node])
		if node == 0 {
			l.unpinThread()
			bits := uint8(64)
			if words := entryResults(l.result); len(words) != 0 {
				bits = words[0].Bits
			}
			b.Return(b.ConstBits(bits, 0))
			continue
		}
		id := l.unwindNodeID(node)
		if id < 0 {
			if stmt := l.vlaCleanup.Action(id); stmt.Op == "cleanup" {
				if local, ok := l.tryLeaveLocal(stmt); ok {
					l.goTryLanding(local)
				}
			}
		}
		parent := l.vlaCleanup.Parent[node-1]
		saved := l.curNode
		l.curNode = parent
		b.Store64(l.ctxField(goCtxUnwinding), b.Add(b.Load64(l.ctxField(goCtxUnwinding)), b.ConstBits(64, 1)))
		if err := l.runAction(id); err != nil {
			return err
		}
		b.Store64(l.ctxField(goCtxUnwinding), b.Sub(b.Load64(l.ctxField(goCtxUnwinding)), b.ConstBits(64, 1)))
		l.curNode = saved
		b.Jump(l.ladderLabel(parent))
	}
}

// unwindNodeID returns the action id of a scope node.
func (l *intLowerer) unwindNodeID(node int) int {
	for id, n := range l.vlaCleanup.Node {
		if n == node {
			return id
		}
	}
	return 0
}

// tryLeaveLocal reports whether a clean-up statement is the leave action of a
// try frame object, and which local that is.
func (l *intLowerer) tryLeaveLocal(stmt *frontend.IntStatement) (int, bool) {
	call := frontend.DecayCValue(stmt.Expr)
	if call == nil || call.Op != "call" || call.Callee == nil || call.Callee.Name != "__nyancc_try_leave" || len(call.Arguments) != 1 {
		return 0, false
	}
	return frameLocal(call.Arguments[0])
}

// lowerGoABIWrapper builds the Go-visible entry of a go_abi function that
// takes a context: it makes the context, calls the body with it, stops the
// program if an exception arrived with no handler, frees the context and
// returns the body's result.
func lowerGoABIWrapper(fn *frontend.IntFunction, bodySymbol string) (loweredIntFunction, error) {
	b := nyanjit.NewBuilder()
	l := &intLowerer{b: b}
	args := make([]nyanjit.Value, len(fn.Params))
	words := make([]abi.Word, 0, len(fn.Params)+1)
	for i, param := range fn.Params {
		word := entryWord(param.Typ)
		args[i] = b.ParamWord(word)
		words = append(words, word)
	}
	results := entryResults(fn.Result)
	if len(results) != 0 {
		b.Results(results...)
	}
	slot := l.reserveStackArea(8, 8)
	b.Store64(l.stackAddress(slot), b.ConstBits(64, 0))
	failure, ok := b.NewLabel(), b.NewLabel()
	status := b.CallC(callSlot(b, vlaAllocSymbol), l.stackAddress(slot), b.ConstBits(64, 16), b.ConstBits(64, goCtxBytes))
	b.Branch(b.Compare(b.CastUnsigned(status, 32), ir.BranchNotEqual, b.ConstBits(32, 0)), failure)
	b.Jump(ok)
	b.Bind(failure)
	b.CallC(callSlot(b, vlaAbortSymbol))
	b.Jump(ok)
	b.Bind(ok)
	ctx := b.Load64(l.stackAddress(slot))
	b.CallC(callSlot(b, vlaZeroSymbol), ctx, b.ConstBits(32, 0), b.ConstBits(64, goCtxBytes))
	words = append(words, abi.Word{Bits: 64})
	callResults := results
	if callResults == nil {
		callResults = []abi.Word{{Bits: 64}}
	}
	value := b.Call(abi.Go, b.Symbol(bodySymbol), abi.Signature{Params: words, Results: callResults}, append(args, ctx)...)[0]
	b.CallC(callSlot(b, "__nyancc_go_ctx_done"), ctx)
	b.CallC(callSlot(b, vlaFreeSymbol), ctx)
	b.Return(value)
	program, err := b.Finish()
	if err != nil {
		return loweredIntFunction{}, err
	}
	program, err = installStackAreas(program, l.stack)
	return loweredIntFunction{program: program, calls: true, stackAreas: true, results: results, vlaUsed: true, goCalls: true}, err
}

// appendGoStub adds the gate between go_abi functions and C code that raises
// (library/unwind_go.c) when the program has both: a go_abi function and a
// raise or try somewhere. Without them nothing can raise through a call, and
// the program keeps its unwind-free code.
func appendGoStub(units []*frontend.IntTranslationUnit, arch string) ([]*frontend.IntTranslationUnit, error) {
	goABI, raises := false, false
	for _, unit := range units {
		for _, decl := range unit.Declarations {
			if decl.Definition == nil {
				continue
			}
			goABI = goABI || decl.Definition.GoABI
			frontend.GoABIWalk(decl.Definition, func(_ *frontend.IntStatement, e *frontend.IntExpression) {
				if e.Op == "call" && e.Callee != nil {
					switch e.Callee.Name {
					case "__nyancc_raise", "__nyancc_reraise", frontend.TryEnterSymbol:
						raises = true
					}
				}
			}, nil)
		}
	}
	if !goABI || !raises {
		return units, nil
	}
	stub, err := translateIntUnitForTarget(TranslationUnit{
		Source: unwindGoStubImplementation, Options: SourceOptions{Name: unwindGoStubUnitName, IncludeFS: StandardHeaders()},
	}, arch)
	if err != nil {
		return nil, fmt.Errorf("compile the gate of Go-ABI calls: %w", err)
	}
	return append(units, stub), nil
}

// xcallNeeded reports whether a call from this go_abi body goes through the
// gate: the body can catch, and the callee is a nyancc C function (or unknown).
func (l *intLowerer) xcallNeeded(expr *frontend.IntExpression) bool {
	if !l.goABI || !l.hasCtx || !l.function.GoABIChain {
		return false
	}
	if frontend.TakesFrameAddress(expr) {
		return false
	}
	if expr.Callee != nil {
		return expr.Callee.ChainCallee && !frontend.IsJumpIntrinsic(expr.Callee)
	}
	return true
}

// forcedLayout is outboundCallLayout for a call that needs an argument block
// whatever its shape, because an adapter carries it through the gate.
func (l *intLowerer) forcedLayout(signature *frontend.CFunctionType, arguments []*frontend.IntExpression) (*abiCallPlan, error) {
	types := make([]frontend.CType, len(arguments))
	for i, arg := range arguments {
		types[i] = callArgumentType(signature, i, arg)
	}
	plan, err := planCall(l.architecture, signature.Result, types)
	return &plan, err
}

// xcallFinish makes the call of the adapter through the gate and reads the status.
func (l *intLowerer) xcallFinish(adapter nyanjit.Value, arguments []nyanjit.Value, result frontend.CType, rounded bool) (nyanjit.Value, error) {
	if len(arguments) > 3 {
		return nyanjit.Value{}, frontend.GoABIErrorf(frontend.SourcePosition{}, "", l.function, "a call that needs a large argument block cannot go through the gate of a function that can catch exceptions: pass fewer arguments or a pointer")
	}
	name := "__nyancc_xcall"
	if floatingResult(result).result != 0 {
		name = "__nyancc_xcall_f"
	}
	decl := l.helperDecl(name)
	if decl == nil {
		return nyanjit.Value{}, fmt.Errorf("the gate of Go-ABI calls (%s) is not linked", name)
	}
	address, err := l.functionAddress(decl)
	if err != nil {
		return nyanjit.Value{}, err
	}
	args := []nyanjit.Value{adapter, l.ctx}
	args = append(args, arguments...)
	for len(args) < 5 {
		args = append(args, l.b.ConstBits(64, 0))
	}
	l.calls = true
	value := l.callRoundedC(address, floatingResult(result), rounded, args...)
	l.statusBranch()
	return value, nil
}
