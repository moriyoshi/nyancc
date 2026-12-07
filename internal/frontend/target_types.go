package frontend

// withLayout adjusts a type built for the LP64 model to the target's size and
// alignment of kind k. On the LP64 targets the result is the input unchanged,
// so the package-level LP64 types remain comparable with what the parser
// builds there.
func (t Target) withLayout(base CType, k ScalarKind) CType {
	l := t.Scalars[k]
	switch {
	case base.Kind == CFloating:
		if l.Size != base.Width/8 {
			base.Store = l.Size
		}
	case base.Kind == CInteger || base.Kind == CPointer || base.Kind == CNullptr:
		base.Width = l.Size * 8
	}
	if l.Align != 0 && l.Align < l.Size {
		base.MaxAlign = l.Align
	}
	return base
}

// Integer returns the standard integer type of a kind (ScalarChar to
// ScalarLongLong; ScalarChar is signed char or unsigned char, never plain
// char: see TargetPlainChar).
func (t Target) Integer(k ScalarKind, unsigned bool) CType {
	var base CType
	switch k {
	case ScalarChar:
		base = targetSChar
		if unsigned {
			base = targetUChar
		}
	case ScalarShort:
		base = targetShort
		if unsigned {
			base = TargetUShort
		}
	case ScalarInt:
		base = TargetIntType
		if unsigned {
			base = TargetUInt
		}
	case ScalarLong:
		base = TargetLong
		if unsigned {
			base = TargetULong
		}
	case ScalarLongLong:
		base = TargetLongLong
		if unsigned {
			base = targetULongLong
		}
	default:
		panic("frontend: not an integer kind")
	}
	return t.withLayout(base, k)
}

// SizeType is size_t.
func (t Target) SizeType() CType { return t.Integer(t.SizeKind, true) }

// PtrdiffType is ptrdiff_t.
func (t Target) PtrdiffType() CType { return t.Integer(t.PtrdiffKind, false) }

// IntMaxType and UIntMaxType are intmax_t and uintmax_t.
func (t Target) IntMaxType() CType  { return t.Integer(t.IntMaxKind, false) }
func (t Target) UIntMaxType() CType { return t.Integer(t.IntMaxKind, true) }

// IntPtrType and UIntPtrType are intptr_t and uintptr_t.
func (t Target) IntPtrType() CType  { return t.Integer(t.IntPtrKind, false) }
func (t Target) UIntPtrType() CType { return t.Integer(t.IntPtrKind, true) }

// Int64Type and UInt64Type are the exact 64-bit types.
func (t Target) Int64Type() CType  { return t.Integer(t.Int64Kind, false) }
func (t Target) UInt64Type() CType { return t.Integer(t.Int64Kind, true) }

// Long and ULong are long and unsigned long.
func (t Target) Long() CType  { return t.Integer(ScalarLong, false) }
func (t Target) ULong() CType { return t.Integer(ScalarLong, true) }

// LongLong and ULongLong are long long and unsigned long long.
func (t Target) LongLong() CType  { return t.Integer(ScalarLongLong, false) }
func (t Target) ULongLong() CType { return t.Integer(ScalarLongLong, true) }

// Double is the double type of the target.
func (t Target) Double() CType { return t.withLayout(TargetDouble, ScalarDouble) }

// PointerTo is the pointer type to elem on the target.
func (t Target) PointerTo(elem CType) CType {
	return t.withLayout(PointerTo(elem), ScalarPointer)
}

// Nullptr is the type of nullptr.
func (t Target) Nullptr() CType {
	return t.withLayout(targetNullptr, ScalarPointer)
}

// UnsignedOf returns the unsigned integer type that corresponds to a signed
// standard integer type, keeping the target's layout of that kind.
func UnsignedOf(s CType) CType {
	s.Unsigned = true
	if len(s.Name) < 9 || s.Name[:9] != "unsigned " {
		s.Name = "unsigned " + s.Name
	}
	return s
}
