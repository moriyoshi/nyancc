package frontend

import "strings"

// GNU generic atomics (__atomic_*) and the legacy __sync_* built-ins
// (-std=gnu23 only). They operate on plain objects of 1, 2, 4 and 8 bytes.
// Each call becomes an "atomic_builtin" expression of the C11 lowering on the
// object's address cast to a pointer to the same-sized _Atomic integer, so
// the two families share one code path. Pointer operands are accessed as
// unsigned long: unlike C11, GNU arithmetic on a pointer adds bytes. Every
// memory order argument is evaluated and then treated as sequentially
// consistent, which satisfies all of them (docs/IMPLEMENTATION_DEFINED.md).
// The "weak" argument of compare_exchange is evaluated for nothing and
// dropped: the exchange never fails spuriously.

// gnuAtomicAccessType returns the unqualified element type of the object
// ptr points to and the integer type through which it is accessed.
func (p *intParser) gnuAtomicAccessType(name string, ptr *IntExpression, pos SourcePosition, generic bool) (elem, access CType, err error) {
	if !ptr.Typ.IsPointer() || ptr.Typ.Elem.IsVoid() || ptr.Typ.Elem.IsFunction() {
		return elem, access, pos.Errorf("%s requires a pointer to an object", name)
	}
	elem = ptr.Typ.Elem.Unqualified()
	if !elem.isCompleteObject() {
		return elem, access, pos.Errorf("%s requires a pointer to a complete object", name)
	}
	switch {
	case elem.IsPointer():
		access = p.target.UIntPtrType()
	case elem.IsBool():
		access = TargetBool
	case elem.IsInteger() && !elem.BitPrecise:
		access = elem
		if elem.Enum != nil {
			access = elem.Enum.Base
		}
	case generic:
	default:
		return elem, access, pos.Errorf("%s requires a pointer to an integer or pointer object", name)
	}
	if generic && access.Name == "" {
		switch elem.Size() {
		case 1:
			access = targetUChar
		case 2:
			access = TargetUShort
		case 4:
			access = TargetUInt
		case 8:
			access = p.target.UInt64Type()
		}
	}
	switch elem.Size() {
	case 1, 2, 4, 8:
	case 16:
		return elem, access, pos.Errorf("%s: 16-byte atomic operations are not supported", name)
	default:
		return elem, access, pos.Errorf("%s: unsupported object size %d (1, 2, 4 and 8 bytes are supported)", name, elem.Size())
	}
	if access.Name == "" {
		return elem, access, pos.Errorf("%s: unsupported object type %s", name, elem.Name)
	}
	return elem, access.Unqualified(), nil
}

func (p *intParser) atomicObjectPointer(ptr *IntExpression, access CType) *IntExpression {
	atomic, _ := qualifyCType(access, CAtomic)
	return castExpr(p.target.PointerTo(atomic), ptr)
}

// accessThrough dereferences the pointer p (to an object of the element
// type) as the access type.
func (p *intParser) accessThrough(ptr *IntExpression, access CType) *IntExpression {
	return &IntExpression{Op: "deref", Typ: access, Left: castExpr(p.target.PointerTo(access), ptr)}
}

func (p *intParser) gnuAtomicBuiltin(name string, pos SourcePosition) (*IntExpression, error) {
	args, err := p.builtinArguments(name, pos)
	if err != nil {
		return nil, err
	}
	seqCst := func() *IntExpression { return intLiteralExpr(TargetIntType, atomicOrderSeqCst) }
	integerOrders := func(orders []*IntExpression) error {
		for _, o := range orders {
			if !o.Typ.IsInteger() {
				return pos.Errorf("%s: a memory order must have integer type", name)
			}
		}
		return nil
	}
	short := strings.TrimPrefix(strings.TrimPrefix(name, "__atomic_"), "__sync_")
	sync := strings.HasPrefix(name, "__sync_")

	// The built-ins without an object.
	switch short {
	case "thread_fence", "signal_fence":
		if err := p.wantArgs(name, args, pos, 1); err != nil {
			return nil, err
		}
		if err := integerOrders(args); err != nil {
			return nil, err
		}
		return &IntExpression{Op: "atomic_builtin", Operation: short, Typ: TargetVoid, Arguments: args}, nil
	case "synchronize":
		if sync {
			return &IntExpression{Op: "atomic_builtin", Operation: "thread_fence", Typ: TargetVoid, Arguments: []*IntExpression{seqCst()}}, nil
		}
	case "always_lock_free", "is_lock_free":
		if !sync {
			if err := p.wantArgs(name, args, pos, 2); err != nil {
				return nil, err
			}
			size, ok := constantInt(args[0])
			if !ok {
				return nil, pos.Errorf("%s requires a constant size", name)
			}
			result := uint64(0)
			switch size {
			case 1, 2, 4, 8:
				result = 1
			}
			return intLiteralExpr(TargetBool, result), nil
		}
	}

	node := func(op string, access CType, ptr *IntExpression, typ CType, rest ...*IntExpression) *IntExpression {
		return &IntExpression{Op: "atomic_builtin", Operation: op, Typ: typ, Left: p.atomicObjectPointer(ptr, access), Arguments: rest}
	}
	// result converts an access-typed value back to the element type.
	result := func(e *IntExpression, elem, access CType) *IntExpression {
		if elem.Unqualified() == access {
			return e
		}
		return castExpr(elem, e)
	}
	fixed := func(counts ...int) (*IntExpression, CType, CType, error) {
		if err := p.wantArgs(name, args, pos, counts...); err != nil {
			return nil, CType{}, CType{}, err
		}
		elem, access, err := p.gnuAtomicAccessType(name, args[0], pos, false)
		return args[0], elem, access, err
	}
	generic := func(counts ...int) (*IntExpression, CType, CType, error) {
		if err := p.wantArgs(name, args, pos, counts...); err != nil {
			return nil, CType{}, CType{}, err
		}
		elem, access, err := p.gnuAtomicAccessType(name, args[0], pos, true)
		return args[0], elem, access, err
	}
	voidResult := func(e *IntExpression) *IntExpression { return castExpr(TargetVoid, e) }

	if sync {
		return p.gnuSyncBuiltin(name, short, args, pos, node, result)
	}

	switch short {
	case "load_n":
		ptr, elem, access, err := fixed(2)
		if err != nil {
			return nil, err
		}
		if err := integerOrders(args[1:]); err != nil {
			return nil, err
		}
		return result(node("load", access, ptr, access, args[1]), elem, access), nil
	case "load":
		ptr, _, access, err := generic(3)
		if err != nil {
			return nil, err
		}
		if err := integerOrders(args[2:]); err != nil {
			return nil, err
		}
		load := node("load", access, ptr, access, args[2])
		return voidResult(&IntExpression{Op: "=", Typ: access, Left: p.accessThrough(args[1], access), Right: load}), nil
	case "store_n":
		ptr, _, access, err := fixed(3)
		if err != nil {
			return nil, err
		}
		if err := integerOrders(args[2:]); err != nil {
			return nil, err
		}
		return node("store", access, ptr, TargetVoid, castExpr(access, args[1]), args[2]), nil
	case "store":
		ptr, _, access, err := generic(3)
		if err != nil {
			return nil, err
		}
		if err := integerOrders(args[2:]); err != nil {
			return nil, err
		}
		return node("store", access, ptr, TargetVoid, p.accessThrough(args[1], access), args[2]), nil
	case "exchange_n":
		ptr, elem, access, err := fixed(3)
		if err != nil {
			return nil, err
		}
		if err := integerOrders(args[2:]); err != nil {
			return nil, err
		}
		return result(node("exchange", access, ptr, access, castExpr(access, args[1]), args[2]), elem, access), nil
	case "exchange":
		ptr, _, access, err := generic(4)
		if err != nil {
			return nil, err
		}
		if err := integerOrders(args[3:]); err != nil {
			return nil, err
		}
		exchange := node("exchange", access, ptr, access, p.accessThrough(args[1], access), args[3])
		return voidResult(&IntExpression{Op: "=", Typ: access, Left: p.accessThrough(args[2], access), Right: exchange}), nil
	case "compare_exchange_n", "compare_exchange":
		var ptr *IntExpression
		var access CType
		var err error
		if short == "compare_exchange_n" {
			ptr, _, access, err = fixed(6)
		} else {
			ptr, _, access, err = generic(6)
		}
		if err != nil {
			return nil, err
		}
		if !args[1].Typ.IsPointer() {
			return nil, pos.Errorf("%s requires a pointer to the expected value", name)
		}
		if err := integerOrders(args[4:]); err != nil {
			return nil, err
		}
		expected := castExpr(p.target.PointerTo(access), args[1])
		desired := castExpr(access, args[2])
		if short == "compare_exchange" {
			desired = p.accessThrough(args[2], access)
		}
		return node("compare_exchange", access, ptr, TargetBool, expected, desired, args[4], args[5]), nil
	case "add_fetch", "sub_fetch", "and_fetch", "or_fetch", "xor_fetch", "nand_fetch",
		"fetch_add", "fetch_sub", "fetch_and", "fetch_or", "fetch_xor", "fetch_nand":
		ptr, elem, access, err := fixed(3)
		if err != nil {
			return nil, err
		}
		if access.IsBool() {
			return nil, pos.Errorf("%s does not apply to bool", name)
		}
		if err := integerOrders(args[2:]); err != nil {
			return nil, err
		}
		if !args[1].Typ.IsInteger() && !(elem.IsPointer() && args[1].Typ.IsPointer()) {
			return nil, pos.Errorf("%s requires an integer operand", name)
		}
		return result(node(short, access, ptr, access, castExpr(access, args[1]), args[2]), elem, access), nil
	case "test_and_set":
		if err := p.wantArgs(name, args, pos, 2); err != nil {
			return nil, err
		}
		if !args[0].Typ.IsPointer() {
			return nil, pos.Errorf("%s requires a pointer", name)
		}
		if err := integerOrders(args[1:]); err != nil {
			return nil, err
		}
		return node("flag_test_set", TargetBool, args[0], TargetBool, args[1]), nil
	case "clear":
		if err := p.wantArgs(name, args, pos, 2); err != nil {
			return nil, err
		}
		if !args[0].Typ.IsPointer() {
			return nil, pos.Errorf("%s requires a pointer", name)
		}
		if err := integerOrders(args[1:]); err != nil {
			return nil, err
		}
		return node("flag_clear", TargetBool, args[0], TargetVoid, args[1]), nil
	}
	return nil, pos.Errorf("built-in %s is not supported", name)
}

// gnuSyncBuiltin implements the __sync_* family; trailing arguments after the
// fixed ones (gcc's variadic barrier list) are accepted and ignored.
func (p *intParser) gnuSyncBuiltin(name, short string, args []*IntExpression, pos SourcePosition,
	node func(string, CType, *IntExpression, CType, ...*IntExpression) *IntExpression,
	result func(*IntExpression, CType, CType) *IntExpression) (*IntExpression, error) {
	need := map[string]int{"bool_compare_and_swap": 3, "val_compare_and_swap": 3, "lock_release": 1, "lock_test_and_set": 2}
	fixed := 2
	if n, ok := need[short]; ok {
		fixed = n
	}
	if len(args) < fixed {
		return nil, pos.Errorf("%s: too few arguments", name)
	}
	args = args[:fixed]
	if short == "lock_release" && !args[0].Typ.IsPointer() {
		return nil, pos.Errorf("%s requires a pointer", name)
	}
	elem, access, err := p.gnuAtomicAccessType(name, args[0], pos, false)
	if err != nil {
		return nil, err
	}
	if len(args) > 1 && !args[1].Typ.IsInteger() && !args[1].Typ.IsPointer() {
		return nil, pos.Errorf("%s requires an integer or pointer operand", name)
	}
	order := intLiteralExpr(TargetIntType, atomicOrderSeqCst)
	value := func(i int) *IntExpression { return castExpr(access, args[i]) }
	rmw := map[string]string{
		"fetch_and_add": "fetch_add", "fetch_and_sub": "fetch_sub", "fetch_and_or": "fetch_or",
		"fetch_and_and": "fetch_and", "fetch_and_xor": "fetch_xor", "fetch_and_nand": "fetch_nand",
		"add_and_fetch": "add_fetch", "sub_and_fetch": "sub_fetch", "or_and_fetch": "or_fetch",
		"and_and_fetch": "and_fetch", "xor_and_fetch": "xor_fetch", "nand_and_fetch": "nand_fetch",
	}
	if op, ok := rmw[short]; ok {
		if access.IsBool() {
			return nil, pos.Errorf("%s does not apply to bool", name)
		}
		return result(node(op, access, args[0], access, value(1), order), elem, access), nil
	}
	switch short {
	case "bool_compare_and_swap":
		return node("cas_bool", access, args[0], TargetBool, value(1), value(2), order), nil
	case "val_compare_and_swap":
		return result(node("cas_val", access, args[0], access, value(1), value(2), order), elem, access), nil
	case "lock_test_and_set":
		return result(node("exchange", access, args[0], access, value(1), order), elem, access), nil
	case "lock_release":
		return node("store", access, args[0], TargetVoid, intLiteralExpr(access, 0), order), nil
	}
	return nil, pos.Errorf("built-in %s is not supported", name)
}
