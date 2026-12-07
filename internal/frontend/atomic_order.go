package frontend

// Memory order values of the header's memory_order enumeration.
const (
	atomicOrderRelaxed = iota
	atomicOrderConsume
	atomicOrderAcquire
	atomicOrderRelease
	atomicOrderAcqRel
	atomicOrderSeqCst
)

// atomicConstantOrder returns the order when the argument is an integer
// constant expression. Anything else is handled as sequentially consistent
// by the lowering, so it is not diagnosed here.
func atomicConstantOrder(arg *IntExpression) (uint64, bool) {
	if arg == nil || !arg.Typ.IsInteger() {
		return 0, false
	}
	value, err := EvaluateIntConstant(arg)
	if err != nil {
		return 0, false
	}
	return value, true
}

// validateAtomicOrders applies the N3220 7.17.3 and 7.17.7 constraints to
// the constant memory order arguments of one operation. The backend exposes
// only sequentially consistent operations, which satisfy every valid order.
func validateAtomicOrders(op string, orders []*IntExpression, pos SourcePosition) error {
	forbidden := func(arg *IntExpression, what string, bad ...uint64) error {
		value, ok := atomicConstantOrder(arg)
		if !ok {
			return nil
		}
		if value > atomicOrderSeqCst {
			return pos.Errorf("invalid memory order %d for %s", int64(value), what)
		}
		for _, b := range bad {
			if value == b {
				return pos.Errorf("memory order %s is not permitted for %s", atomicOrderName(value), what)
			}
		}
		return nil
	}
	if len(orders) == 0 {
		return nil
	}
	switch op {
	case "load":
		return forbidden(orders[0], "atomic load", atomicOrderRelease, atomicOrderAcqRel)
	case "store":
		return forbidden(orders[0], "atomic store", atomicOrderConsume, atomicOrderAcquire, atomicOrderAcqRel)
	case "flag_clear":
		return forbidden(orders[0], "atomic_flag_clear", atomicOrderConsume, atomicOrderAcquire, atomicOrderAcqRel)
	case "compare_exchange":
		if err := forbidden(orders[0], "compare-exchange success order"); err != nil {
			return err
		}
		return forbidden(orders[1], "compare-exchange failure order", atomicOrderRelease, atomicOrderAcqRel)
	default:
		return forbidden(orders[0], "atomic "+op)
	}
}

func atomicOrderName(v uint64) string {
	names := []string{"memory_order_relaxed", "memory_order_consume", "memory_order_acquire", "memory_order_release", "memory_order_acq_rel", "memory_order_seq_cst"}
	if v < uint64(len(names)) {
		return names[v]
	}
	return "invalid"
}
