package frontend

import "strings"

// atomicBuiltin parses the generic operations after the header has supplied
// the default memory orders. Each argument is represented exactly once.
func (p *intParser) atomicBuiltin() (*IntExpression, error) {
	op := strings.TrimPrefix(p.peek(), "__nyancc_atomic_")
	pos := p.Position()
	p.at++
	if err := p.expect("("); err != nil {
		return nil, err
	}
	counts := map[string]int{"init": 2, "is_lock_free": 1, "load": 2, "store": 3, "exchange": 3, "compare_exchange": 5, "fetch_add": 3, "fetch_sub": 3, "fetch_or": 3, "fetch_xor": 3, "fetch_and": 3, "flag_test_set": 2, "flag_clear": 2, "thread_fence": 1, "signal_fence": 1}
	count, ok := counts[op]
	if !ok {
		return nil, pos.Errorf("unknown atomic operation %s", op)
	}
	args := make([]*IntExpression, count)
	for i := range args {
		if i > 0 {
			if err := p.expect(","); err != nil {
				return nil, err
			}
		}
		arg, err := p.expression(1)
		if err != nil {
			return nil, err
		}
		args[i] = p.decay(arg)
	}
	if err := p.expect(")"); err != nil {
		return nil, err
	}
	e := &IntExpression{Op: "atomic_builtin", Operation: op, Typ: TargetVoid}
	if op == "thread_fence" || op == "signal_fence" {
		if !args[0].Typ.IsInteger() {
			return nil, pos.Errorf("atomic memory order must have integer type")
		}
		if err := validateAtomicOrders(op, args, pos); err != nil {
			return nil, err
		}
		e.Arguments = args
		return e, nil
	}
	object := args[0]
	if !object.Typ.IsPointer() || !object.Typ.Elem.IsAtomic() {
		return nil, pos.Errorf("atomic operation requires a pointer to an atomic object")
	}
	typ := object.Typ.Elem.Unqualified()
	if !(typ.IsInteger() || typ.IsPointer() || typ.IsFloating() || typ.IsComplex() || typ.IsNullptr() || typ.IsRecord()) || !typ.isCompleteObject() || (!object.Typ.Elem.AtomicUsesRuntime() && typ.Size() != 1 && typ.Size() != 2 && typ.Size() != 4 && typ.Size() != 8) {
		return nil, pos.Errorf("unsupported atomic object type %s", typ.Name)
	}
	if op != "load" && op != "is_lock_free" && object.Typ.Elem.Qualifiers()&CConst != 0 {
		return nil, pos.Errorf("atomic operation requires a non-const object")
	}
	if strings.HasPrefix(op, "fetch_") {
		if (!typ.IsInteger() || typ.IsBool()) && !(typ.IsPointer() && (op == "fetch_add" || op == "fetch_sub") && typ.Elem.isCompleteObject()) {
			return nil, pos.Errorf("invalid atomic fetch operand type %s", typ.Name)
		}
	}
	if (op == "flag_test_set" || op == "flag_clear") && !typ.IsBool() {
		return nil, pos.Errorf("atomic flag operation requires atomic_flag")
	}
	switch op {
	case "load", "exchange", "fetch_add", "fetch_sub", "fetch_or", "fetch_xor", "fetch_and":
		e.Typ = typ
	case "compare_exchange", "flag_test_set", "is_lock_free":
		e.Typ = TargetBool
	}
	if op == "compare_exchange" {
		expected := args[1].Typ
		if !expected.IsPointer() || !CompatibleCType(*expected.Elem, typ) {
			return nil, pos.Errorf("atomic compare exchange requires a pointer to the corresponding non-atomic unqualified type")
		}
	}
	valueIndex := -1
	switch op {
	case "init", "store", "exchange", "fetch_add", "fetch_sub", "fetch_or", "fetch_xor", "fetch_and":
		valueIndex = 1
	case "compare_exchange":
		valueIndex = 2
	}
	if valueIndex >= 0 {
		to := typ
		if typ.IsPointer() && (op == "fetch_add" || op == "fetch_sub") {
			to = p.target.PtrdiffType()
			if !args[valueIndex].Typ.IsInteger() {
				return nil, pos.Errorf("atomic pointer arithmetic requires an integer operand")
			}
		}
		converted, err := p.coerceCValue(args[valueIndex], to)
		if err != nil {
			return nil, pos.Errorf("atomic value: %v", err)
		}
		args[valueIndex] = converted
	}
	orderStart := count
	switch op {
	case "load", "flag_test_set", "flag_clear":
		orderStart = 1
	case "store", "exchange", "fetch_add", "fetch_sub", "fetch_or", "fetch_xor", "fetch_and":
		orderStart = 2
	case "compare_exchange":
		orderStart = 3
	}
	for _, arg := range args[orderStart:] {
		if !arg.Typ.IsInteger() {
			return nil, pos.Errorf("atomic memory order must have integer type")
		}
	}
	if err := validateAtomicOrders(op, args[orderStart:], pos); err != nil {
		return nil, err
	}
	e.Left, e.Arguments = object, args[1:]
	return e, nil
}
