package nyancc

import (
	"github.com/moriyoshi/nyanjit"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func (l *intLowerer) atomicRuntimeCall(name string, args ...nyanjit.Value) nyanjit.Value {
	l.reject386("atomic aggregates (the runtime library)")
	if l.atomicBuiltins == nil {
		l.atomicBuiltins = make(map[string]struct{})
	}
	l.atomicBuiltins[name] = struct{}{}
	l.calls = true
	b := l.b
	return b.CallC(callSlot(b, atomicRuntimeSymbol(name)), args...)
}

func (l *intLowerer) atomicRuntimeOrder() nyanjit.Value {
	return l.b.ConstNative(5) // GNU atomic runtime ABI uses 5 for sequential consistency.
}

func (l *intLowerer) atomicRuntimeLoad(address nyanjit.Value, typ frontend.CType) nyanjit.Value {
	result := l.newStackArea(typ.Size(), typ.Align())
	l.atomicRuntimeCall("__atomic_load", l.b.ConstNative(uint64(typ.Size())), address, result, l.atomicRuntimeOrder())
	return result
}

func (l *intLowerer) atomicRuntimeStore(address, source nyanjit.Value, typ frontend.CType) {
	l.atomicRuntimeCall("__atomic_store", l.b.ConstNative(uint64(typ.Size())), address, source, l.atomicRuntimeOrder())
}

// The runtime overwrites expected on failure, just like the C generic function.
func (l *intLowerer) atomicRuntimeCompareExchange(address, expected, desired nyanjit.Value, typ frontend.CType) nyanjit.Value {
	order := l.atomicRuntimeOrder()
	success := l.atomicRuntimeCall("__atomic_compare_exchange", l.b.ConstNative(uint64(typ.Size())), address, expected, desired, order, order)
	return l.b.CastUnsigned(success, uint8(frontend.TargetBool.MachineBits()))
}

func (l *intLowerer) updateAtomicMemory(expr *frontend.IntExpression, address, right nyanjit.Value) (nyanjit.Value, error) {
	b := l.b
	typ := expr.Left.Typ
	previous := l.atomicRuntimeLoad(address, typ)
	retry := b.NewLabel()
	b.Jump(retry)
	b.Bind(retry)
	next, err := l.binaryValue(expr.Operation, expr.CalcType, expr.Typ, expr.Right.Typ, previous, right)
	if err != nil {
		return nyanjit.Value{}, err
	}
	next, err = l.convertValue(next, expr.CalcType, expr.Typ)
	if err != nil {
		return nyanjit.Value{}, err
	}
	b.Branch(b.IsZero(l.atomicRuntimeCompareExchange(address, previous, next, typ)), retry)
	if expr.Op == "postupdate" {
		return previous, nil
	}
	return next, nil
}
