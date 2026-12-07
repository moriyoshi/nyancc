package nyancc

import (
	"github.com/moriyoshi/nyanjit"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// Keep the value in a machine-sized register, extending the logical sign bit
// or clearing padding so subsequent operations see the C value.
func canonicalBitInt(b *nyanjit.Builder, value nyanjit.Value, typ frontend.CType) nyanjit.Value {
	if !typ.BitPrecise || typ.Width == typ.MachineBits() {
		return value
	}
	bits := uint8(typ.MachineBits())
	if typ.Unsigned {
		return b.And(value, b.ConstBits(bits, frontend.IntMask(typ.Width)))
	}
	shift := bits - uint8(typ.Width)
	return b.ShiftRightArithmetic(b.ShiftLeft(value, shift), shift)
}

func scalarConstant(b *nyanjit.Builder, typ frontend.CType, bits uint64) nyanjit.Value {
	return b.ConstBits(uint8(typ.MachineBits()), frontend.IntegerStorageBits(bits, typ))
}

// convertIntValue preserves the source type's sign when widening, even when
// the destination is unsigned; a narrowing conversion keeps the low bits.
func convertIntValue(b *nyanjit.Builder, value nyanjit.Value, from, to frontend.CType) nyanjit.Value {
	fromBits, toBits := from.MachineBits(), to.MachineBits()
	if fromBits != toBits {
		value = b.CastUnsigned(value, uint8(toBits))
		if fromBits < toBits && !from.Unsigned {
			shift := uint8(toBits - fromBits)
			value = b.ShiftRightArithmetic(b.ShiftLeft(value, shift), shift)
		}
	}
	return canonicalBitInt(b, value, to)
}

func scalarCallResult(b *nyanjit.Builder, value nyanjit.Value, typ frontend.CType) nyanjit.Value {
	value = b.CastUnsigned(value, uint8(typ.MachineBits()))
	return canonicalBitInt(b, value, typ)
}
