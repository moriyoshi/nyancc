package nyancc

import (
	"fmt"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/moriyoshi/nyanjit/ir"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func atomicSignalFenceTemplate(target compile.Target, context compile.Context) (intNativeTemplate, error) {
	// The call to this function is the compiler barrier. The callee need not
	// access C objects or issue a hardware memory fence.
	b := nyanjit.NewBuilder()
	b.Return(b.ConstNative(0))
	body, err := b.Finish()
	if err != nil {
		return intNativeTemplate{}, err
	}
	return compileIntTemplate(target, loweredIntFunction{program: body}, compile.Func{
		ABI: abi.C, Context: context,
		Stack: compile.StackPolicy{Practice: abi.StackPlatform, BytesAvailable: 4096},
	}, atomicSignalFenceSymbol)
}

// atomicBuiltinExpression lowers the stdatomic operations to nyanjit's
// sequentially consistent primitives. Strengthening a weaker explicit order
// to sequential consistency preserves the ordering required by C.
func (l *intLowerer) atomicBuiltinExpression(expr *frontend.IntExpression) (nyanjit.Value, error) {
	b := l.b
	var address nyanjit.Value
	var object frontend.CType
	var err error
	if expr.Left != nil {
		address, err = l.expression(expr.Left)
		if err != nil {
			return nyanjit.Value{}, err
		}
		if !expr.Left.Typ.IsPointer() || expr.Left.Typ.Elem == nil {
			return nyanjit.Value{}, fmt.Errorf("atomic operation requires an object pointer")
		}
		object = *expr.Left.Typ.Elem
	}
	args := make([]nyanjit.Value, len(expr.Arguments))
	for i, arg := range expr.Arguments {
		args[i], err = l.expression(arg)
		if err != nil {
			return nyanjit.Value{}, err
		}
	}
	if l.ilp32() && expr.Left != nil && object.AtomicUsesRuntime() {
		return nyanjit.Value{}, unsupported386("atomic aggregates (the runtime library)")
	}
	zero := func() nyanjit.Value { return b.ConstBits(32, 0) }
	switch expr.Operation {
	case "thread_fence":
		b.Fence()
		return zero(), nil
	case "signal_fence":
		// An opaque call acts as a compiler barrier without emitting a
		// hardware fence. The linked function returns immediately.
		l.signalFence = true
		l.calls = true
		b.CallC(callSlot(b, atomicSignalFenceSymbol))
		return zero(), nil
	case "is_lock_free":
		if object.AtomicUsesRuntime() {
			// The query is a property of the type. Objects with weaker
			// alignment can straddle the runtime's lock-free access unit.
			if object.Align() < object.Size() {
				return b.ConstBits(uint8(expr.Typ.MachineBits()), 0), nil
			}
			result := l.atomicRuntimeCall("__atomic_is_lock_free", b.ConstNative(uint64(object.Size())), address)
			return b.CastUnsigned(result, uint8(expr.Typ.MachineBits())), nil
		}
		bits := object.MachineBits()
		if !object.IsMemoryValue() && (bits == 8 || bits == 16 || bits == 32 || bits == 64) {
			return b.ConstBits(uint8(expr.Typ.MachineBits()), 1), nil
		}
		return b.ConstBits(uint8(expr.Typ.MachineBits()), 0), nil
	}
	if object.AtomicUsesRuntime() {
		size := b.ConstNative(uint64(object.Size()))
		order := l.atomicRuntimeOrder()
		switch expr.Operation {
		case "load":
			return l.atomicRuntimeLoad(address, object), nil
		case "init":
			l.copyObjectBytes(address, args[0], object.Size())
			return zero(), nil
		case "store":
			l.atomicRuntimeStore(address, args[0], object)
			return zero(), nil
		case "exchange":
			result := l.newStackArea(object.Size(), object.Align())
			l.atomicRuntimeCall("__atomic_exchange", size, address, args[0], result, order)
			return result, nil
		case "compare_exchange":
			return l.atomicRuntimeCompareExchange(address, args[0], args[1], object), nil
		default:
			return nyanjit.Value{}, fmt.Errorf("atomic %s is unsupported for %s", expr.Operation, object.Name)
		}
	}
	bits := object.MachineBits()
	if object.IsMemoryValue() || (bits != 8 && bits != 16 && bits != 32 && bits != 64) {
		return nyanjit.Value{}, fmt.Errorf("atomic %s is unsupported for %s", expr.Operation, object.Name)
	}
	var desired nyanjit.Value
	switch expr.Operation {
	case "init", "store", "exchange":
		desired, err = l.convertValue(args[0], expr.Arguments[0].Typ, object)
	case "compare_exchange":
		desired, err = l.convertValue(args[1], expr.Arguments[1].Typ, object)
	}
	if err != nil {
		return nyanjit.Value{}, err
	}
	switch expr.Operation {
	case "load":
		return canonicalBitInt(b, b.AtomicLoad(address, uint8(bits)), object), nil
	case "init":
		b.StoreBits(address, desired)
		return zero(), nil
	case "store":
		b.AtomicStore(address, desired)
		return zero(), nil
	case "exchange":
		return canonicalBitInt(b, b.AtomicSwap(address, desired), object), nil
	case "compare_exchange":
		expectedAddress := args[0]
		expected := b.LoadBits(expectedAddress, uint8(bits))
		observed := b.AtomicCompareSwap(address, expected, desired)
		success := b.Compare(observed, ir.BranchEqual, expected)
		result := b.PredicateValue(success, uint8(expr.Typ.MachineBits()))
		done := b.NewLabel()
		b.Branch(success, done)
		b.StoreBits(expectedAddress, observed)
		b.Jump(done)
		b.Bind(done)
		return result, nil
	case "flag_test_set":
		old := b.AtomicSwap(address, b.ConstBits(uint8(bits), 1))
		return b.PredicateValue(b.IsZero(old).Not(), uint8(expr.Typ.MachineBits())), nil
	case "flag_clear":
		b.AtomicStore(address, b.ConstBits(uint8(bits), 0))
		return zero(), nil
	case "fetch_add", "fetch_sub", "fetch_and", "fetch_or", "fetch_xor":
		var value nyanjit.Value
		if object.IsPointer() {
			value = convertValue(b, args[0], expr.Arguments[0].Typ, l.ptrdiffType())
			size, err := l.runtimeSize(*object.Elem)
			if err != nil {
				return nyanjit.Value{}, err
			}
			value = b.Mul(value, size)
		} else {
			value = convertValue(b, args[0], expr.Arguments[0].Typ, object)
		}
		// A bit-precise integer can have padding bits in its storage unit.
		// A direct machine-width RMW can leave those bits noncanonical, so
		// recompute and normalize the replacement for each CAS attempt.
		if object.BitPrecise && object.Width != object.MachineBits() {
			retry := b.NewLabel()
			b.Jump(retry)
			b.Bind(retry)
			old := b.AtomicLoad(address, uint8(bits))
			var next nyanjit.Value
			switch expr.Operation {
			case "fetch_add":
				next = b.Add(old, value)
			case "fetch_sub":
				next = b.Sub(old, value)
			case "fetch_and":
				next = b.And(old, value)
			case "fetch_or":
				next = b.Or(old, value)
			case "fetch_xor":
				next = b.Xor(old, value)
			}
			next = canonicalBitInt(b, next, object)
			observed := b.AtomicCompareSwap(address, old, next)
			b.Branch(b.Compare(observed, ir.BranchNotEqual, old), retry)
			return canonicalBitInt(b, old, object), nil
		}
		var old nyanjit.Value
		switch expr.Operation {
		case "fetch_sub":
			value = b.Sub(b.ConstBits(uint8(bits), 0), value)
			fallthrough
		case "fetch_add":
			old = b.AtomicAdd(address, value)
		case "fetch_and":
			old = b.AtomicAnd(address, value)
		case "fetch_or":
			old = b.AtomicOr(address, value)
		case "fetch_xor":
			old = b.AtomicXor(address, value)
		}
		return canonicalBitInt(b, old, object), nil
	case "add_fetch", "sub_fetch", "and_fetch", "or_fetch", "xor_fetch", "nand_fetch", "fetch_nand":
		// GNU __atomic_op_fetch and __atomic_fetch_nand (gnu_atomic.go).
		value := convertValue(b, args[0], expr.Arguments[0].Typ, object)
		return l.gnuAtomicRMW(expr.Operation, address, value, object, uint8(bits)), nil
	case "cas_val", "cas_bool":
		// __sync_val_compare_and_swap and __sync_bool_compare_and_swap: the
		// expected value is passed by value.
		expected := convertValue(b, args[0], expr.Arguments[0].Typ, object)
		replacement := convertValue(b, args[1], expr.Arguments[1].Typ, object)
		observed := b.AtomicCompareSwap(address, expected, replacement)
		if expr.Operation == "cas_val" {
			return canonicalBitInt(b, observed, object), nil
		}
		return b.PredicateValue(b.Compare(observed, ir.BranchEqual, expected), uint8(expr.Typ.MachineBits())), nil
	default:
		return nyanjit.Value{}, fmt.Errorf("unsupported atomic operation %q", expr.Operation)
	}
}

// gnuAtomicRMW lowers the GNU read-modify-write forms the C11 operations
// lack: the new-value results (add_fetch ...) and nand.
func (l *intLowerer) gnuAtomicRMW(op string, address, value nyanjit.Value, object frontend.CType, bits uint8) nyanjit.Value {
	b := l.b
	switch op {
	case "add_fetch":
		return b.Add(b.AtomicAdd(address, value), value)
	case "sub_fetch":
		negated := b.Sub(b.ConstBits(bits, 0), value)
		return b.Sub(b.AtomicAdd(address, negated), value)
	case "and_fetch":
		return b.And(b.AtomicAnd(address, value), value)
	case "or_fetch":
		return b.Or(b.AtomicOr(address, value), value)
	case "xor_fetch":
		return b.Xor(b.AtomicXor(address, value), value)
	}
	// nand: a compare-and-swap loop.
	retry := b.NewLabel()
	b.Jump(retry)
	b.Bind(retry)
	old := b.AtomicLoad(address, bits)
	next := b.Xor(b.And(old, value), b.ConstBits(bits, frontend.IntMask(int(bits))))
	observed := b.AtomicCompareSwap(address, old, next)
	b.Branch(b.Compare(observed, ir.BranchNotEqual, old), retry)
	if op == "fetch_nand" {
		return canonicalBitInt(b, old, object)
	}
	return canonicalBitInt(b, next, object)
}
