package frontend

// TargetInt keeps the integer evaluator's type names while declarations and
// expressions also carry pointer and array types.
type TargetInt = CType

var (
	targetSChar     = TargetInt{Name: "signed char", Width: 8, Rank: 1, Unsigned: false}
	targetUChar     = TargetInt{Name: "unsigned char", Width: 8, Rank: 1, Unsigned: true}
	targetShort     = TargetInt{Name: "short", Width: 16, Rank: 2, Unsigned: false}
	TargetUShort    = TargetInt{Name: "unsigned short", Width: 16, Rank: 2, Unsigned: true}
	TargetIntType   = TargetInt{Name: "int", Width: 32, Rank: 3, Unsigned: false}
	TargetUInt      = TargetInt{Name: "unsigned int", Width: 32, Rank: 3, Unsigned: true}
	TargetLong      = TargetInt{Name: "long", Width: 64, Rank: 4, Unsigned: false}
	TargetULong     = TargetInt{Name: "unsigned long", Width: 64, Rank: 4, Unsigned: true}
	TargetLongLong  = TargetInt{Name: "long long", Width: 64, Rank: 5, Unsigned: false}
	targetULongLong = TargetInt{Name: "unsigned long long", Width: 64, Rank: 5, Unsigned: true}
)

// TargetPromote handles ordinary non-bit-field types on this target.
func TargetPromote(t TargetInt) TargetInt {
	t = t.Unqualified()
	if t.Enum != nil {
		t = t.Enum.Base
	}
	if t.BitPrecise {
		return t
	}
	if t.Rank < TargetIntType.Rank {
		return TargetIntType
	}
	return t
}

// compareIntRank implements the rank ordering for standard and bit-precise
// integer types. Standard types outrank bit-precise types of equal width.
func compareIntRank(a, b CType) int {
	if !a.BitPrecise && !b.BitPrecise {
		return a.Rank - b.Rank
	}
	if a.Width != b.Width {
		return a.Width - b.Width
	}
	if a.BitPrecise == b.BitPrecise {
		return 0
	}
	if a.BitPrecise {
		return -1
	}
	return 1
}

// TargetCommonInt applies the integer usual arithmetic conversions.
// Inputs must be ordinary types listed above.
func TargetCommonInt(a, b TargetInt) TargetInt {
	a, b = TargetPromote(a), TargetPromote(b)
	if a == b {
		return a
	}
	if a.Unsigned == b.Unsigned {
		if compareIntRank(a, b) > 0 {
			return a
		}
		return b
	}
	s, u := a, b
	if s.Unsigned {
		s, u = u, s
	}
	if compareIntRank(u, s) >= 0 {
		return u
	}
	if s.Width > u.Width {
		return s
	}
	if s.BitPrecise {
		return bitIntType(s.Width, true)
	}
	if s.Rank < 3 || s.Rank > 5 {
		panic("unsupported target integer type")
	}
	return UnsignedOf(s)
}

// targetShiftType uses the promoted left operand, independent of the right.
func targetShiftType(left TargetInt) TargetInt {
	return TargetPromote(left)
}
