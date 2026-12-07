package nyancc

import (
	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/ir"
	"github.com/nyanjit/nyancc/internal/frontend"
)

const (
	vlaAllocSymbol = "c:vla:posix_memalign"
	vlaFreeSymbol  = "c:vla:free"
	vlaZeroSymbol  = "c:vla:memset"
	vlaAbortSymbol = "c:vla:abort"

	// vlaInlineBytes is the largest VLA kept in a buffer of the frame (one
	// per declaration) and allocaArenaBytes the frame arena of a function
	// that calls alloca; larger blocks come from the allocator. A frame
	// buffer needs no allocator call (a system call per object in freestanding
	// images). Go-ABI bodies never use them: their stack can move.
	vlaInlineBytes   = 256
	allocaArenaBytes = 512
)

func (l *intLowerer) allocateVLA(stmt *frontend.IntStatement) error {
	b := l.b
	l.vlaUsed = true
	l.calls = true

	// A jump back to a checkpoint before this declaration can bypass the
	// original scope exit. Reuse the frame slot after releasing its old object.
	l.releaseVLA(stmt.Local)
	failure, done := b.NewLabel(), b.NewLabel()
	size, err := l.vlaStorageSize(stmt.Typ, failure)
	if err != nil {
		return err
	}
	slot := &l.locals[stmt.Local]
	address := l.stackAddress(slot.area)
	initialize := b.NewLabel()
	if slot.inline != nil {
		// A small object lives in a buffer of the frame: no allocator call
		// and nothing to release (releaseVLA tells it by the address).
		heap := b.NewLabel()
		b.Branch(b.Compare(size, ir.BranchAbove, l.wordConst(vlaInlineBytes)), heap)
		l.storeWord(address, l.stackAddress(*slot.inline))
		b.Jump(initialize)
		b.Bind(heap)
	}
	alloc := l.callTarget(l.loadWord(l.symbol(vlaAllocSymbol)))
	status := b.CallC(alloc, address, l.wordConst(uint64(slot.vlaAlign)), size)
	b.Branch(b.Compare(b.CastUnsigned(status, 32), ir.BranchNotEqual, b.ConstBits(32, 0)), failure)
	b.Jump(initialize)
	b.Bind(initialize)
	if stmt.ArrayInit != nil {
		zero := l.callTarget(l.loadWord(l.symbol(vlaZeroSymbol)))
		b.CallC(zero, l.loadWord(address), b.ConstBits(32, 0), size)
	}
	b.Jump(done)
	b.Bind(failure)
	b.CallC(l.callTarget(l.loadWord(l.symbol(vlaAbortSymbol))))
	b.Jump(done)
	b.Bind(done)
	return nil
}

func (l *intLowerer) vlaStorageSize(typ frontend.CType, failure nyanjit.Label) (nyanjit.Value, error) {
	b := l.b
	if !typ.IsVLA() {
		return l.wordConst(uint64(typ.Size())), nil
	}
	elem, err := l.vlaStorageSize(*typ.Elem, failure)
	if err != nil {
		return nyanjit.Value{}, err
	}
	count, err := l.runtimeArrayCount(typ)
	if err != nil {
		return nyanjit.Value{}, err
	}
	zero := l.wordConst(0)
	if typ.Bound != nil {
		invalid := ir.BranchEqual
		if !typ.Bound.Expr.Typ.Unsigned {
			invalid = ir.BranchLessEqual
		}
		b.Branch(b.Compare(count, invalid, zero), failure)
	}
	b.Branch(b.Compare(b.MulHigh(elem, count), ir.BranchNotEqual, zero), failure)
	return b.Mul(elem, count), nil
}

// runScopeActions performs the actions of a plan entry list: VLA releases,
// clean-up calls and deferred statements, in the order given. In a registered
// function each action first makes its parent the active state, so a raise
// inside the action unwinds only what is left.
func (l *intLowerer) runScopeActions(ids []int) error {
	saved := l.curNode
	defer func() { l.curNode = saved }()
	for _, id := range ids {
		if l.hasCtx {
			l.curNode = l.parentNode(id)
		}
		if l.tracksState() {
			l.setState(l.parentNode(id))
		}
		if err := l.runAction(id); err != nil {
			return err
		}
	}
	return nil
}

func (l *intLowerer) runAction(id int) error {
	if id >= 0 {
		if l.locals[id].allocaList {
			l.releaseAlloca(id)
			return nil
		}
		l.releaseVLA(id)
		return nil
	}
	stmt := l.vlaCleanup.Action(id)
	if stmt.Op == "defer" {
		_, err := l.statement(stmt.ThenBranch)
		return err
	}
	_, err := l.expression(frontend.DecayCValue(stmt.Expr))
	return err
}

func (l *intLowerer) releaseVLA(local int) {
	b := l.b
	l.vlaUsed = true
	l.calls = true
	slot := l.stackAddress(l.locals[local].area)
	address := l.loadWord(slot)
	skip := b.NewLabel()
	zero := l.wordConst(0)
	b.Branch(b.Compare(address, ir.BranchEqual, zero), skip)
	l.storeWord(slot, zero)
	if inline := l.locals[local].inline; inline != nil {
		b.Branch(b.Compare(address, ir.BranchEqual, l.stackAddress(*inline)), skip)
	}
	b.CallC(l.callTarget(l.loadWord(l.symbol(vlaFreeSymbol))), address)
	b.Jump(skip)
	b.Bind(skip)
}

func bindVLARuntime(library *hostedLibrary, functions, overrides map[string]uintptr) error {
	for _, binding := range []struct{ symbol, native string }{
		{vlaAllocSymbol, "posix_memalign"},
		{vlaFreeSymbol, "free"},
		{vlaZeroSymbol, "memset"},
		{vlaAbortSymbol, "abort"},
	} {
		addr := overrides[binding.symbol]
		if addr == 0 {
			var err error
			addr, err = library.resolve(binding.native)
			if err != nil {
				return err
			}
		}
		functions[binding.symbol] = addr
	}
	return nil
}

// alloca (docs/IMPLEMENTATION_DEFINED.md, "alloca"): each executed call takes a
// heap block from the same allocator as VLAs and links it into the function's
// list, whose head is the hidden local list. A block is laid out as
//
//	base            what the allocator returned (aligned to the block's alignment)
//	base+align-2w   next block of the list (w is the word: 8 bytes, 4 on 386)
//	base+align-w    base, to free the block
//	base+align      the pointer the program gets, align bytes to the end
//
// so the user pointer is aligned like the block and the header sits just
// below it. The exits of the function free the whole list as the outermost
// scope action (runAction), after clean-ups, defers and VLA releases.
func (l *intLowerer) allocaBlock(expr *frontend.IntExpression) (nyanjit.Value, error) {
	b := l.b
	l.vlaUsed = true
	l.calls = true
	size, err := l.expression(frontend.DecayCValue(expr.Left))
	if err != nil {
		return nyanjit.Value{}, err
	}
	align := l.wordConst(expr.Literal)
	word := int(wordBits(l.architecture) / 8)
	// size + align must not wrap (the block holds the header below the
	// user pointer; a request that large cannot be met anyway).
	total := b.Add(size, align)
	if l.allocaOut == nil {
		area := l.reserveStackArea(word, word)
		l.allocaOut = &area
	}
	failure, done := b.NewLabel(), b.NewLabel()
	if list := l.locals[expr.Local]; list.inline != nil {
		// First the arena of the frame: a block that fits is carved from it
		// and linked with a zero base, which the release does not free.
		heap := b.NewLabel()
		b.Branch(b.Compare(size, ir.BranchAbove, l.wordConst(allocaArenaBytes)), heap)
		arena := l.stackAddress(*list.inline)
		cursor := l.stackAddress(*list.cursor)
		start := b.Add(arena, l.loadWord(cursor))
		mask := l.wordConst(^(expr.Literal - 1))
		user := b.And(b.Add(start, l.wordConst(uint64(2*word)+expr.Literal-1)), mask)
		end := b.Add(user, size)
		b.Branch(b.Compare(end, ir.BranchAbove, b.Add(arena, l.wordConst(allocaArenaBytes))), heap)
		l.storeWord(cursor, b.Sub(end, arena))
		head := l.stackAddress(list.area)
		l.storeWord(b.Sub(user, l.wordConst(uint64(2*word))), l.loadWord(head))
		l.storeWord(b.Sub(user, l.wordConst(uint64(word))), l.wordConst(0))
		l.storeWord(head, user)
		b.Jump(done)
		b.Bind(heap)
	}
	b.Branch(b.Compare(total, ir.BranchBelow, size), failure)
	out := l.stackAddress(*l.allocaOut)
	alloc := l.callTarget(l.loadWord(l.symbol(vlaAllocSymbol)))
	status := b.CallC(alloc, out, align, total)
	b.Branch(b.Compare(b.CastUnsigned(status, 32), ir.BranchNotEqual, b.ConstBits(32, 0)), failure)
	head := l.stackAddress(l.locals[expr.Local].area)
	base := l.loadWord(l.stackAddress(*l.allocaOut))
	user := b.Add(base, align)
	l.storeWord(b.Sub(user, l.wordConst(uint64(2*word))), l.loadWord(head))
	l.storeWord(b.Sub(user, l.wordConst(uint64(word))), base)
	l.storeWord(head, user)
	b.Jump(done)
	b.Bind(failure)
	b.CallC(l.callTarget(l.loadWord(l.symbol(vlaAbortSymbol))))
	b.Jump(done)
	b.Bind(done)
	// The head is the block just made; reading it back keeps the result
	// valid on the join (the failure edge never returns).
	return l.loadWord(l.stackAddress(l.locals[expr.Local].area)), nil
}

// releaseAlloca frees every block of the list, newest first. The head is
// kept in memory and updated as the list shrinks, so a pad that runs again
// after a raise inside a free never frees a block twice.
func (l *intLowerer) releaseAlloca(local int) {
	b := l.b
	l.vlaUsed = true
	l.calls = true
	loop, done := b.NewLabel(), b.NewLabel()
	b.Jump(loop)
	b.Bind(loop)
	word := uint64(wordBits(l.architecture) / 8)
	head := l.stackAddress(l.locals[local].area)
	block := l.loadWord(head)
	b.Branch(b.Compare(block, ir.BranchEqual, l.wordConst(0)), done)
	l.storeWord(head, l.loadWord(b.Sub(block, l.wordConst(2*word))))
	base := l.loadWord(b.Sub(block, l.wordConst(word)))
	if l.locals[local].inline != nil {
		b.Branch(b.Compare(base, ir.BranchEqual, l.wordConst(0)), loop)
	}
	b.CallC(l.callTarget(l.loadWord(l.symbol(vlaFreeSymbol))), base)
	b.Jump(loop)
	b.Bind(done)
}
