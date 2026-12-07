package nyancc

import (
	"fmt"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/ir"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// The lowering side of the unwind chain (docs/DESIGN-unwind.md, "Chain
// design"). A registered function owns one record in its frame:
//
//	prologue: key = __nyancc_unwind_push(&rec, name)
//	          if (checkpoint(&rec.resume, key) != 0) goto pad
//	scope entry (a clean-up, defer or VLA declaration): rec.state = node
//	scope action at an exit edge: rec.state = parent(node); run the action
//	every normal exit: __nyancc_unwind_pop(&rec)
//	pad: while (rec.state != rec.stop && rec.state != 0)
//	         { run the action of rec.state, after setting rec.state to its parent }
//	     __nyancc_unwind_next(&rec)
//
// An unwinder resumes the checkpoint with the stop state it wants (0 runs
// everything). All that the pad touches lives in memory: the record, the
// objects the clean-up calls take the address of, VLA slots, and (for
// defer) every local and parameter, which persistLocals forces.

// recordLayout is struct __nyancc_rec and struct __nyancc_try of
// headers/stdunwind.h for the target: every member is a word (unsigned long,
// long or a pointer), so the offsets of a 32-bit target are the halves of the
// 64-bit ones in the constants of the front end.
type recordLayout struct {
	size, self, headp, resume, state, stop, tryResume int
}

func (l *intLowerer) records() recordLayout {
	r := recordLayout{
		size: frontend.UnwindRecordSize, self: frontend.UnwindRecordSelf, headp: frontend.UnwindRecordHeadp,
		resume: frontend.UnwindRecordResume, state: frontend.UnwindRecordState, stop: frontend.UnwindRecordState + 8,
		tryResume: frontend.UnwindTryResume,
	}
	if wordBits(l.architecture) == 32 {
		r.size, r.self, r.headp, r.resume, r.state, r.stop, r.tryResume = r.size/2, r.self/2, r.headp/2, r.resume/2, r.state/2, r.stop/2, r.tryResume/2
	}
	return r
}

type unwindFrame struct {
	rec     stackArea
	pad     nyanjit.Label
	nodeIDs []int // action id of each state node
	// boundary: the record only marks an entry from outside nyancc's chain; a
	// function with no scopes of its own has no pad and keeps no state.
	boundary, padless bool
}

func (l *intLowerer) recAddress() nyanjit.Value {
	return l.stackAddress(l.unwind.rec)
}

func (l *intLowerer) recField(offset int) nyanjit.Value {
	return l.offsetAddress(l.recAddress(), offset)
}

func (l *intLowerer) unwindCall(name string, args ...nyanjit.Value) (nyanjit.Value, error) {
	decl := l.helperDecl(name)
	if decl == nil {
		return nyanjit.Value{}, fmt.Errorf("the unwind runtime does not declare %s", name)
	}
	address, err := l.functionAddress(decl)
	if err != nil {
		return nyanjit.Value{}, err
	}
	l.calls = true
	return l.b.CallC(l.callTarget(address), args...), nil
}

// beginUnwind emits the prologue of a registered function.
func (l *intLowerer) beginUnwind(fn *frontend.IntFunction) error {
	b := l.b
	l.calls = true
	l.unwind = &unwindFrame{rec: l.reserveStackArea(l.records().size, 8), boundary: fn.Boundary, padless: !fn.Unwind}
	kind := uint64(0)
	if fn.Boundary {
		kind |= 1
	}
	if fn.PlainScopes {
		kind |= 2
	}
	if !fn.Unwind {
		// No scope action at all, so no pad and no pop to skip: with a nyancc
		// caller the library registers nothing (a function with only VLAs
		// has a pad and keeps its record).
		kind |= 8
	}
	l.unwind.nodeIDs = make([]int, len(l.vlaCleanup.Parent))
	for id, node := range l.vlaCleanup.Node {
		l.unwind.nodeIDs[node-1] = id
	}
	name := l.wordConst(0)
	if fn.UnwindName != nil {
		var err error
		if name, err = l.expression(frontend.DecayCValue(fn.UnwindName)); err != nil {
			return err
		}
	}
	var key nyanjit.Value
	var err error
	if fn.Boundary {
		// May be entered from outside the chain: the library compares the
		// return address with the code of the nyancc functions that take part.
		// A nyancc caller needs no boundary record, and a function with no scope
		// of its own then needs no record at all (it answers 0 and leaves
		// the record's self word 0, which the pop notices).
		key, err = l.unwindCall(frontend.UnwindEnterSymbol, l.recAddress(), name, l.wordConst(kind), l.addressWord(b.ReturnAddress()))
	} else {
		key, err = l.unwindCall(frontend.UnwindPushSymbol, l.recAddress(), name, l.wordConst(kind))
	}
	if err != nil {
		return err
	}
	if l.unwind.padless {
		return nil
	}
	l.jumps = true
	l.unwind.pad = b.NewLabel()
	status := b.Checkpoint(l.checkpointOperand(l.recField(l.records().resume)), l.checkpointOperand(key))
	b.Branch(b.Compare(b.CastNative(status), ir.BranchNotEqual, b.ConstNative(0)), l.unwind.pad)
	return nil
}

// setState records the innermost active scope action.
func (l *intLowerer) setState(node int) {
	if !l.tracksState() {
		return
	}
	l.storeWord(l.recField(l.records().state), l.wordConst(uint64(node)))
}

// declareAction is called where a clean-up, defer or VLA declaration is
// reached: from then on its scope is active.
func (l *intLowerer) declareAction(id int) {
	if l.hasCtx {
		l.curNode = l.vlaCleanup.Node[id]
	}
	if l.tracksState() {
		l.setState(l.vlaCleanup.Node[id])
	}
}

// tracksState reports whether the function keeps a scope state for a pad.
func (l *intLowerer) tracksState() bool {
	return l.unwind != nil && !l.unwind.padless
}

func (l *intLowerer) parentNode(id int) int {
	return l.vlaCleanup.Parent[l.vlaCleanup.Node[id]-1]
}

// exitScopes runs the scope actions of a function exit, then leaves the
// chain.
func (l *intLowerer) exitScopes(ids []int) error {
	if err := l.runScopeActions(ids); err != nil {
		return err
	}
	if l.unwind != nil {
		return l.popRecord()
	}
	return nil
}

// popRecord unlinks the function's record: head = rec->prev, after checking
// that the record is intact and is the head. Anything else calls the library,
// which names the first skipped scope and stops the program.
func (l *intLowerer) popRecord() error {
	b := l.b
	slow, done := b.NewLabel(), b.NewLabel()
	rec := l.recAddress()
	if l.unwind.boundary && l.unwind.padless {
		// A boundary function without scopes of its own pushes nothing when
		// a nyancc function called it (self == 0).
		b.Branch(b.IsZero(l.loadWord(l.recField(l.records().self))), done)
	}
	// One predicate per exit edge (nyanjit limits a function's predicate
	// nodes): self == &record and *headp == &record, as one test.
	headp := l.loadWord(l.recField(l.records().headp))
	wrong := b.Or(b.Xor(l.loadWord(l.recField(l.records().self)), rec), b.Xor(l.loadWord(headp), rec))
	b.Branch(b.IsZero(wrong).Not(), slow)
	l.storeWord(headp, l.loadWord(l.recAddress()))
	b.Jump(done)
	b.Bind(slow)
	if _, err := l.unwindCall(frontend.UnwindPopSymbol, l.recAddress()); err != nil {
		return err
	}
	b.Jump(done)
	b.Bind(done)
	return nil
}

// emitUnwindPad lowers the landing pad after the body.
func (l *intLowerer) emitUnwindPad() error {
	b := l.b
	u := l.unwind
	if u.padless {
		return nil
	}
	b.Bind(u.pad)
	loop, done := b.NewLabel(), b.NewLabel()
	b.Bind(loop)
	state := l.loadWord(l.recField(l.records().state))
	stop := l.loadWord(l.recField(l.records().stop))
	b.Branch(b.Compare(state, ir.BranchEqual, stop), done)
	b.Branch(b.Compare(state, ir.BranchEqual, l.wordConst(0)), done)
	for n, id := range u.nodeIDs {
		next := b.NewLabel()
		b.Branch(b.Compare(state, ir.BranchNotEqual, l.wordConst(uint64(n+1))), next)
		l.storeWord(l.recField(l.records().state), l.wordConst(uint64(l.vlaCleanup.Parent[n])))
		if err := l.runAction(id); err != nil {
			return err
		}
		b.Jump(loop)
		b.Bind(next)
	}
	b.Bind(done)
	if _, err := l.unwindCall(frontend.UnwindNextSymbol, l.recAddress()); err != nil {
		return err
	}
	b.Bind(b.NewLabel())
	// Unreachable: the unwind helper never returns. The return still has to
	// match the declared result word.
	bits := wordBits(l.architecture)
	if words := entryResults(l.result); len(words) != 0 {
		bits = words[0].Bits
	}
	b.Return(b.ConstBits(bits, 0))
	return nil
}

// tryEnter lowers __nyancc_try_enter(frame): link the frame to this function's
// record, then checkpoint the handler entry in the frame.
func (l *intLowerer) tryEnter(expr *frontend.IntExpression) (nyanjit.Value, error) {
	b := l.b
	if l.unwind == nil {
		return nyanjit.Value{}, fmt.Errorf("%s: this function has no unwind record", expr.Callee.Name)
	}
	args, err := l.jumpArguments(expr, 1)
	if err != nil {
		return nyanjit.Value{}, err
	}
	frame := args[0]
	key, err := l.unwindCall(frontend.TryLinkSymbol, frame, l.recAddress())
	if err != nil {
		return nyanjit.Value{}, err
	}
	status := b.Checkpoint(l.checkpointOperand(l.offsetAddress(frame, l.records().tryResume)), l.checkpointOperand(key))
	return scalarCallResult(b, status, expr.Typ), nil
}
