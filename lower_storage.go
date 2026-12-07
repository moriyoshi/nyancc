package nyancc

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/ir"
	"github.com/nyanjit/nyancc/internal/frontend"
)

type objectSlot struct {
	memory         bool
	directArgument bool
	area           stackArea
	value          nyanjit.Var
	vlaAlign       int
	allocaList     bool // the hidden head of the alloca blocks (lower_vla.go)
	// inline is the frame buffer small blocks use instead of the allocator:
	// a VLA's own buffer, or the alloca arena of the function (cursor holds
	// the bytes of the arena used so far). Nil in go_abi bodies.
	inline *stackArea
	cursor *stackArea
}

type stackArea struct {
	index int
	align int
}

func markAddressable(stmt *frontend.IntStatement, params, locals []objectSlot) {
	if stmt == nil {
		return
	}
	if stmt.Op == "decl" && stmt.ArrayInit != nil {
		locals[stmt.Local].memory = true
	}
	for _, bound := range stmt.Bounds {
		markAddressableExpr(bound.Expr, params, locals)
	}
	markAddressableExpr(stmt.Expr, params, locals)
	markAddressableExpr(stmt.Update, params, locals)
	for _, elem := range stmt.ArrayInit {
		markAddressableExpr(elem.Expr, params, locals)
	}
	for _, child := range stmt.Statements {
		markAddressable(child, params, locals)
	}
	markAddressable(stmt.ThenBranch, params, locals)
	markAddressable(stmt.ElseBranch, params, locals)
}

func markAddressableExpr(expr *frontend.IntExpression, params, locals []objectSlot) {
	if expr == nil {
		return
	}
	for _, bound := range expr.Bounds {
		markAddressableExpr(bound.Expr, params, locals)
	}
	if expr.Op == "compound_literal" && expr.Local >= 0 {
		locals[expr.Local].memory = true
	}
	if expr.Op == "addr" || expr.Op == "decay" {
		switch expr.Left.Op {
		case "parameter":
			params[expr.Left.Parameter].memory = true
		case "local":
			locals[expr.Left.Local].memory = true
		}
	}
	if (expr.Op == "=" || expr.Op == "compound" || expr.Op == "postupdate") && expr.Left.Op == "parameter" {
		params[expr.Left.Parameter].directArgument = false
	}
	markAddressableExpr(expr.Left, params, locals)
	markAddressableExpr(expr.Right, params, locals)
	markAddressableExpr(expr.Otherwise, params, locals)
	for _, arg := range expr.Arguments {
		markAddressableExpr(arg, params, locals)
	}
	for _, elem := range expr.CompoundInit {
		markAddressableExpr(elem.Expr, params, locals)
	}
	if expr.Body != nil {
		markAddressable(expr.Body, params, locals)
	}
}

// Reserve frame slots before any control flow, so a bound remains available
// across branches and is overwritten each time its declarator is reached.
func (l *intLowerer) reserveBounds(bounds []*frontend.CArrayBound) {
	for _, bound := range bounds {
		if bound == nil {
			continue
		}
		if _, exists := l.bounds[bound]; exists {
			continue
		}
		var area stackArea
		if !bound.Discard {
			area = l.reserveStackArea(int(wordBits(l.architecture)/8), int(wordBits(l.architecture)/8))
		}
		l.bounds[bound] = area
		l.reserveExpressionChoices(bound.Expr)
	}
}

func (l *intLowerer) evaluateBounds(bounds []*frontend.CArrayBound) error {
	for _, bound := range bounds {
		if bound == nil || bound.Expr == nil {
			continue
		}
		value, err := l.expression(frontend.DecayCValue(bound.Expr))
		if err != nil {
			return err
		}
		if bound.Discard {
			continue
		}
		area, exists := l.bounds[bound]
		if !exists {
			return fmt.Errorf("unreserved variable array bound")
		}
		value, err = l.convertValue(value, bound.Expr.Typ, l.sizeType())
		if err != nil {
			return err
		}
		l.b.StoreBits(l.stackAddress(area), value)
	}
	return nil
}

func (l *intLowerer) runtimeSize(typ frontend.CType) (nyanjit.Value, error) {
	if !typ.IsArray() || !typ.IsVLA() {
		return l.wordConst(uint64(typ.Size())), nil
	}
	elem, err := l.runtimeSize(*typ.Elem)
	if err != nil {
		return nyanjit.Value{}, err
	}
	count, err := l.runtimeArrayCount(typ)
	if err != nil {
		return nyanjit.Value{}, err
	}
	return l.b.Mul(elem, count), nil
}

func (l *intLowerer) runtimeArrayCount(typ frontend.CType) (nyanjit.Value, error) {
	if typ.Bound == nil {
		return l.wordConst(uint64(typ.Count)), nil
	}
	area, exists := l.bounds[typ.Bound]
	if !exists || typ.Bound.Expr == nil {
		return nyanjit.Value{}, fmt.Errorf("variable array bound is unavailable")
	}
	return l.loadWord(l.stackAddress(area)), nil
}

const stackSymbolPrefix = "$nyancc.stack."

func (l *intLowerer) allocateObject(slot *objectSlot, typ frontend.CType, align int, initial nyanjit.Value) {
	if !slot.memory {
		slot.value = l.b.Var(initial)
		return
	}
	slot.area = l.reserveStackArea(typ.Size(), max(typ.Align(), align))
	if !typ.IsArray() && !typ.IsMemoryValue() {
		l.b.StoreBits(l.stackAddress(slot.area), initial)
	}
}

func (l *intLowerer) newStackArea(bytes, align int) nyanjit.Value {
	return l.stackAddress(l.reserveStackArea(bytes, align))
}

func (l *intLowerer) reserveStackArea(bytes, align int) stackArea {
	area := stackArea{index: len(l.stack), align: align}
	// NyanJIT stack areas support alignment through 16 bytes. Reserve extra
	// space and round the resulting pointer for stronger object alignment.
	if align > 16 {
		bytes += align - 1
	}
	l.stack = append(l.stack, ir.StackArea{Bytes: bytes, Align: min(align, 16)})
	return area
}

func (l *intLowerer) stackAddress(area stackArea) nyanjit.Value {
	// Derive a fresh address from the frame at each use. An earlier temporary
	// address could otherwise be spilled to a slot reused before longjmp.
	var address nyanjit.Value
	if l.frame != nil {
		address = l.offsetAddress(l.loadWord(l.symbol(frameBaseSymbol)), l.frame.offsets[area.index])
	} else {
		address = l.symbol(stackSymbolPrefix + strconv.Itoa(area.index))
	}
	if area.align > 16 {
		mask := uint64(area.align - 1)
		return l.b.And(l.b.Add(address, l.wordConst(mask)), l.wordConst(^mask))
	}
	return address
}

// The Builder's StackData requires a compile-time Go type. Its IR supports
// runtime layout choices, so give the finished Builder program explicit
// stack areas and replace the private address placeholders before lowering.
func installStackAreas(program *ir.SealedProgram, areas []ir.StackArea) (*ir.SealedProgram, error) {
	raw := program.Clone()
	base := len(raw.StackAreas)
	raw.StackAreas = append(raw.StackAreas, areas...)
	for i, instr := range raw.Instructions {
		suffix, ok := strings.CutPrefix(instr.Symbol, stackSymbolPrefix)
		if !ok {
			continue
		}
		idx, err := strconv.Atoi(suffix)
		if err != nil || idx < 0 || idx >= len(areas) || instr.Op != ir.OpConst {
			return nil, fmt.Errorf("invalid compiler stack address %q", instr.Symbol)
		}
		raw.Instructions[i] = ir.Instruction{
			Op:   ir.OpStackAddress,
			Type: instr.Type,
			Bits: instr.Bits,
			Imm:  uint64(base + idx),
		}
	}
	return ir.SealOwned(raw)
}

func (l *intLowerer) localSlot(expr *frontend.IntExpression) (objectSlot, bool) {
	switch expr.Op {
	case "parameter":
		return l.params[expr.Parameter], true
	case "local":
		return l.locals[expr.Local], true
	default:
		return objectSlot{}, false
	}
}

func (l *intLowerer) addressOf(expr *frontend.IntExpression) (nyanjit.Value, error) {
	if slot, ok := l.localSlot(expr); ok {
		if slot.vlaAlign != 0 {
			return l.loadWord(l.stackAddress(slot.area)), nil
		}
		if slot.memory {
			return l.stackAddress(slot.area), nil
		}
		return nyanjit.Value{}, fmt.Errorf("object has no addressable storage")
	}
	switch expr.Op {
	case "compound_literal":
		if err := l.evaluateBounds(expr.Bounds); err != nil {
			return nyanjit.Value{}, err
		}
		area := l.locals[expr.Local].area
		object := func() nyanjit.Value { return l.stackAddress(area) }
		if err := l.initializeAutomaticObject(object, expr.Typ, expr.CompoundInit); err != nil {
			return nyanjit.Value{}, err
		}
		return object(), nil
	case "object":
		if err := l.evaluateBounds(expr.Bounds); err != nil {
			return nyanjit.Value{}, err
		}
		return l.objectAddress(expr.Object)
	case "deref":
		return l.expression(expr.Left)
	case "member":
		var base nyanjit.Value
		var err error
		if expr.Left.Typ.IsAtomic() {
			// Forming a member address does not load the enclosing object.
			// A read or write of that member has undefined behavior in C.
			base, err = l.addressOf(expr.Left)
		} else {
			base, err = l.expression(expr.Left)
		}
		if err != nil {
			return nyanjit.Value{}, err
		}
		return l.offsetAddress(base, expr.Member.Offset), nil
	default:
		return nyanjit.Value{}, fmt.Errorf("cannot take address of %q", expr.Op)
	}
}

// Assignment and comma expressions can leave their aggregate value in an
// existing object. Copy that value before exposing an array member's address
// so the pointer can observe the temporary throughout the full expression.
func (l *intLowerer) arrayDecayAddress(expr *frontend.IntExpression) (nyanjit.Value, error) {
	record := expr
	offset := 0
	for record.Op == "member" {
		offset += record.Member.Offset
		record = record.Left
	}
	if record.Op != "=" && record.Op != "," {
		return l.addressOf(expr)
	}
	value, err := l.expression(record)
	if err != nil {
		return nyanjit.Value{}, err
	}
	temporary := l.newStackArea(record.Typ.Size(), record.Typ.Align())
	l.copyRecord(temporary, value, record.Typ)
	return l.offsetAddress(temporary, offset), nil
}

func (l *intLowerer) readLvalue(expr *frontend.IntExpression) (nyanjit.Value, error) {
	if slot, ok := l.localSlot(expr); ok && !slot.memory {
		if slot.directArgument {
			return l.inlineArguments[expr.Parameter], nil
		}
		return l.b.Get(slot.value), nil
	}
	address, err := l.addressOf(expr)
	if err != nil {
		return nyanjit.Value{}, err
	}
	if expr.Typ.AtomicUsesRuntime() {
		return l.atomicRuntimeLoad(address, expr.Typ), nil
	}
	if expr.Typ.IsArray() || expr.Typ.IsMemoryValue() {
		return address, nil
	}
	if expr.Op == "member" && expr.Member.BitField {
		return l.loadBitField(address, expr.Member), nil
	}
	return l.loadScalar(address, expr.Typ), nil
}

func (l *intLowerer) loadScalar(address nyanjit.Value, typ frontend.CType) nyanjit.Value {
	if typ.IsAtomic() {
		if typ.AtomicUsesRuntime() {
			l.reject386("atomic aggregates (the runtime library)")
		}
		value := l.b.AtomicLoad(address, uint8(typ.MachineBits()))
		return canonicalBitInt(l.b, value, typ)
	}
	value := l.b.LoadBits(address, uint8(typ.MachineBits()))
	return canonicalBitInt(l.b, value, typ)
}

// Bit-fields are accessed byte by byte so an adjacent non-bit-field member is
// never touched, even when the field's declared type is wider than its span.
func (l *intLowerer) loadBitField(address nyanjit.Value, member *frontend.CMember) nyanjit.Value {
	b := l.b
	width := uint8(member.Typ.MachineBits())
	value := b.ConstBits(width, 0)
	for byteIndex := 0; byteIndex < (member.Shift+member.Bits+7)/8; byteIndex++ {
		start := max(byteIndex*8, member.Shift)
		end := min(byteIndex*8+8, member.Shift+member.Bits)
		count := end - start
		part := b.LoadBits(l.offsetAddress(address, byteIndex), 8)
		if start%8 != 0 {
			part = b.ShiftRight(part, uint8(start%8))
		}
		part = b.And(part, b.ConstBits(8, (uint64(1)<<count)-1))
		part = b.CastUnsigned(part, width)
		if start > member.Shift {
			part = b.ShiftLeft(part, uint8(start-member.Shift))
		}
		value = b.Or(value, part)
	}
	return l.normalizeBitField(value, member)
}

func (l *intLowerer) normalizeBitField(value nyanjit.Value, member *frontend.CMember) nyanjit.Value {
	b := l.b
	if member.Bits < member.Typ.MachineBits() {
		shift := uint8(member.Typ.MachineBits() - member.Bits)
		value = b.ShiftLeft(value, shift)
		if member.Typ.Unsigned || member.Typ.IsBool() {
			value = b.ShiftRight(value, shift)
		} else {
			value = b.ShiftRightArithmetic(value, shift)
		}
	}
	return value
}

// value has already been converted to the declared base type.
func (l *intLowerer) storeBitField(address, value nyanjit.Value, member *frontend.CMember) nyanjit.Value {
	b := l.b
	value = l.normalizeBitField(value, member)
	for byteIndex := 0; byteIndex < (member.Shift+member.Bits+7)/8; byteIndex++ {
		start := max(byteIndex*8, member.Shift)
		end := min(byteIndex*8+8, member.Shift+member.Bits)
		count := end - start
		byteShift := start % 8
		mask := byte(((uint64(1) << count) - 1) << byteShift)
		part := value
		if start > member.Shift {
			part = b.ShiftRight(part, uint8(start-member.Shift))
		}
		part = b.CastUnsigned(part, 8)
		if byteShift != 0 {
			part = b.ShiftLeft(part, uint8(byteShift))
		}
		part = b.And(part, b.ConstBits(8, uint64(mask)))
		at := l.offsetAddress(address, byteIndex)
		if mask != 0xff {
			previous := b.LoadBits(at, 8)
			part = b.Or(b.And(previous, b.ConstBits(8, uint64(^mask))), part)
		}
		b.StoreBits(at, part)
	}
	return value
}

func (l *intLowerer) writeSlot(slot objectSlot, value nyanjit.Value) {
	if slot.memory {
		l.b.StoreBits(l.stackAddress(slot.area), value)
	} else {
		l.b.Set(slot.value, value)
	}
}

func (l *intLowerer) writeLvalue(expr *frontend.IntExpression, value nyanjit.Value) error {
	if slot, ok := l.localSlot(expr); ok && !expr.Typ.IsAtomic() {
		l.writeSlot(slot, value)
		return nil
	}
	address, err := l.addressOf(expr)
	if err != nil {
		return err
	}
	l.storeObjectValue(address, value, expr.Typ)
	return nil
}

func (l *intLowerer) storeObjectValue(address, value nyanjit.Value, typ frontend.CType) {
	if typ.AtomicUsesRuntime() {
		l.reject386("atomic aggregates (the runtime library)")
	}
	switch {
	case typ.AtomicUsesRuntime():
		l.atomicRuntimeStore(address, value, typ)
	case typ.IsAtomic():
		l.b.AtomicStore(address, value)
	default:
		l.b.StoreBits(address, value)
	}
}

// Capture the lvalue before reading the old value so address computations
// such as a[i++] are not repeated when the result is stored.
func (l *intLowerer) updateExpression(expr *frontend.IntExpression) (nyanjit.Value, error) {
	if expr.Left.Typ.IsAtomic() {
		return l.updateAtomicLvalue(expr)
	}
	b := l.b
	slot, isLocal := l.localSlot(expr.Left)
	inVariable := isLocal && !slot.memory
	var address, old, right nyanjit.Value
	rightFirst := !inVariable && l.addressLate(expr.Left) && l.mayCall(expr.Right)
	if rightFirst {
		// The operands are unsequenced: call before forming the address of a
		// frame object, which may not be live across a call (go_abi_objects.go).
		var err error
		if right, err = l.expression(expr.Right); err != nil {
			return nyanjit.Value{}, err
		}
	}
	if inVariable {
		old = b.Get(slot.value)
	} else {
		var err error
		address, err = l.addressOf(expr.Left)
		if err != nil {
			return nyanjit.Value{}, err
		}
		if expr.Left.Typ.IsMemoryValue() {
			old = address
			if expr.Op == "postupdate" {
				old = l.newStackArea(expr.Left.Typ.Size(), expr.Left.Typ.Align())
				l.copyRecord(old, address, expr.Left.Typ)
			}
		} else if expr.Left.Op == "member" && expr.Left.Member.BitField {
			old = l.loadBitField(address, expr.Left.Member)
		} else {
			old = l.loadScalar(address, expr.Left.Typ)
		}
	}
	if !rightFirst {
		var err error
		if right, err = l.expression(expr.Right); err != nil {
			return nyanjit.Value{}, err
		}
	}
	value, err := l.binaryValue(expr.Operation, expr.CalcType, expr.Left.Typ, expr.Right.Typ, old, right)
	if err != nil {
		return nyanjit.Value{}, err
	}
	value, err = l.convertValue(value, expr.CalcType, expr.Typ)
	if err != nil {
		return nyanjit.Value{}, err
	}
	if inVariable {
		b.Set(slot.value, value)
	} else {
		if expr.Typ.IsMemoryValue() {
			l.copyRecord(address, value, expr.Typ)
		} else if expr.Left.Op == "member" && expr.Left.Member.BitField {
			value = l.storeBitField(address, value, expr.Left.Member)
		} else {
			b.StoreBits(address, value)
		}
	}
	if expr.Op == "postupdate" {
		return old, nil
	}
	return value, nil
}

// A compound atomic update evaluates the address and other operand once.
// The calculation is retried if another thread changes the observed value.
func (l *intLowerer) updateAtomicLvalue(expr *frontend.IntExpression) (nyanjit.Value, error) {
	b := l.b
	var address, right nyanjit.Value
	var err error
	if l.addressLate(expr.Left) && l.mayCall(expr.Right) {
		if right, err = l.expression(expr.Right); err != nil {
			return nyanjit.Value{}, err
		}
		if address, err = l.addressOf(expr.Left); err != nil {
			return nyanjit.Value{}, err
		}
	} else {
		if address, err = l.addressOf(expr.Left); err != nil {
			return nyanjit.Value{}, err
		}
		if right, err = l.expression(expr.Right); err != nil {
			return nyanjit.Value{}, err
		}
	}
	if expr.Left.Typ.AtomicUsesRuntime() {
		return l.updateAtomicMemory(expr, address, right)
	}
	expected := l.choices[expr]
	b.Set(expected, b.AtomicLoad(address, uint8(expr.Typ.MachineBits())))
	retry := b.NewLabel()
	b.Jump(retry)
	b.Bind(retry)
	observed := b.Get(expected)
	old := canonicalBitInt(b, observed, expr.Typ)
	value, err := l.binaryValue(expr.Operation, expr.CalcType, expr.Typ, expr.Right.Typ, old, right)
	if err != nil {
		return nyanjit.Value{}, err
	}
	value, err = l.convertValue(value, expr.CalcType, expr.Typ)
	if err != nil {
		return nyanjit.Value{}, err
	}
	previous := b.AtomicCompareSwap(address, observed, value)
	b.Set(expected, previous)
	b.Branch(b.Compare(previous, ir.BranchNotEqual, observed), retry)
	if expr.Op == "postupdate" {
		return old, nil
	}
	return value, nil
}

func (l *intLowerer) offsetAddress(address nyanjit.Value, offset int) nyanjit.Value {
	if offset == 0 {
		return address
	}
	return l.b.Add(address, l.b.ConstBits(l.addressBits(), uint64(offset)))
}

func (l *intLowerer) copyRecord(dst, src nyanjit.Value, typ frontend.CType) {
	if l.programRuntime && typ.Size() > 256 {
		l.moveObjectBytes(dst, src, typ.Size())
		return
	}
	stride := min(typ.Align(), 8)
	for offset := 0; offset < typ.Size(); offset += stride {
		value := l.b.LoadBits(l.offsetAddress(src, offset), uint8(stride*8))
		l.b.StoreBits(l.offsetAddress(dst, offset), value)
	}
}

func (l *intLowerer) copyObjectBytes(dst, src nyanjit.Value, size int) {
	if l.programRuntime && size > 256 {
		l.moveObjectBytes(dst, src, size)
		return
	}
	offset := 0
	for _, stride := range [...]int{8, 4, 2, 1} {
		for size-offset >= stride {
			value := l.b.LoadBits(l.offsetAddress(src, offset), uint8(stride*8))
			l.b.StoreBits(l.offsetAddress(dst, offset), value)
			offset += stride
		}
	}
}

func (l *intLowerer) moveObjectBytes(dst, src nyanjit.Value, size int) {
	b := l.b
	l.calls, l.memoryUsed = true, true
	b.CallC(l.callTarget(l.loadWord(l.symbol(objectMoveSymbol))), dst, src, l.wordConst(uint64(size)))
}

func (l *intLowerer) zeroObjectBytes(dst nyanjit.Value, size, stride int) {
	if size == 0 {
		return
	}
	b := l.b
	if l.programRuntime && size > 256 {
		l.calls, l.memoryUsed = true, true
		b.CallC(l.callTarget(l.loadWord(l.symbol(objectZeroSymbol))), dst, b.ConstBits(32, 0), l.wordConst(uint64(size)))
		return
	}
	zero := b.ConstBits(uint8(stride*8), 0)
	for offset := 0; offset < size; offset += stride {
		b.StoreBits(l.offsetAddress(dst, offset), zero)
	}
}

func (l *intLowerer) initializeAutomaticAggregate(stmt *frontend.IntStatement) error {
	area := l.locals[stmt.Local].area
	return l.initializeAutomaticObject(func() nyanjit.Value { return l.stackAddress(area) }, stmt.Typ, stmt.ArrayInit)
}

// initializeAutomaticObject takes a function that forms the object's address,
// called wherever the address is used: an initializer may call, and a frame
// address cannot be live across a call in a go_abi body.
func (l *intLowerer) initializeAutomaticObject(object func() nyanjit.Value, typ frontend.CType, init []frontend.CInitElement) error {
	b := l.b
	stride := min(typ.Align(), 8)
	explicit := make([]int, 0, len(init))
	for _, elem := range init {
		if elem.Field == nil && elem.Typ.Size() == stride && elem.Offset%stride == 0 {
			explicit = append(explicit, elem.Offset)
		}
	}
	// Clear unspecified storage each time this declaration is reached.
	// An explicit scalar may cover less than one naturally aligned store.
	slices.Sort(explicit)
	start := 0
	for _, offset := range slices.Compact(explicit) {
		l.zeroObjectBytes(l.offsetAddress(object(), start), offset-start, stride)
		start = offset + stride
	}
	l.zeroObjectBytes(l.offsetAddress(object(), start), typ.Size()-start, stride)
	for _, elem := range init {
		if elem.Clear {
			destination := l.offsetAddress(object(), elem.Offset)
			if elem.Field != nil {
				l.storeBitField(destination, b.ConstBits(uint8(elem.Typ.MachineBits()), 0), elem.Field)
			} else {
				l.zeroObjectBytes(destination, elem.Typ.Size(), min(elem.Typ.Align(), 8))
			}
			continue
		}
		value, err := l.expression(elem.Expr)
		if err != nil {
			return err
		}
		destination := l.offsetAddress(object(), elem.Offset)
		if elem.Typ.IsMemoryValue() {
			l.copyRecord(destination, value, elem.Typ)
			continue
		}
		value, err = l.convertValue(value, elem.Expr.Typ, elem.Typ)
		if err != nil {
			return err
		}
		if elem.Field != nil {
			l.storeBitField(destination, value, elem.Field)
		} else {
			b.StoreBits(destination, value)
		}
	}
	return nil
}
