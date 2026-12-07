package nyancc

import (
	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/ir"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// checkedIntegerValue computes in a 128-bit two's-complement accumulator.
// This accommodates every sum and difference of 64-bit C integer values.
// For products, the unsigned 64-by-64 product also fits in 128 bits; its
// bit pattern cannot be mistaken for a sign-extended 64-bit negative result.
func checkedIntegerValue(b *nyanjit.Builder, op string, left, right nyanjit.Value, leftType, rightType, resultType frontend.CType) (value nyanjit.Value, overflow nyanjit.Value) {
	wideType := frontend.CType{Width: 64}
	zero := b.ConstBits(64, 0)
	left = convertIntValue(b, left, leftType, wideType)
	right = convertIntValue(b, right, rightType, wideType)
	leftHigh, rightHigh := zero, zero
	if !leftType.Unsigned {
		leftHigh = b.ShiftRightArithmetic(left, 63)
	}
	if !rightType.Unsigned {
		rightHigh = b.ShiftRightArithmetic(right, 63)
	}

	var low, high nyanjit.Value
	switch op {
	case "+":
		low = b.Add(left, right)
		carry := b.PredicateValue(b.Compare(low, ir.BranchBelow, left), 64)
		high = b.Add(b.Add(leftHigh, rightHigh), carry)
	case "-":
		low = b.Sub(left, right)
		borrow := b.PredicateValue(b.Compare(left, ir.BranchBelow, right), 64)
		high = b.Sub(b.Sub(leftHigh, rightHigh), borrow)
	case "*":
		low = b.Mul(left, right)
		// The cross terms account for sign-extension of each operand.
		high = b.Sub(checkedUnsignedMulHigh(b, left, right), b.Add(b.And(leftHigh, right), b.And(rightHigh, left)))
	default:
		panic("invalid checked integer operator")
	}

	// Truncate to the destination, then compare its 128-bit extension with
	// the exact result. This handles arbitrary _BitInt widths as well.
	value = convertIntValue(b, low, wideType, resultType)
	extended := convertIntValue(b, value, resultType, wideType)
	extendedHigh := zero
	if !resultType.Unsigned {
		extendedHigh = b.ShiftRightArithmetic(extended, 63)
	}
	lowMismatch := b.PredicateValue(b.Compare(low, ir.BranchNotEqual, extended), 8)
	highMismatch := b.PredicateValue(b.Compare(high, ir.BranchNotEqual, extendedHigh), 8)
	return value, b.Or(lowMismatch, highMismatch)
}

// checkedUnsignedMulHigh returns the high half of the full unsigned product,
// using four 32-bit limbs without requiring a target-specific multiply-high.
func checkedUnsignedMulHigh(b *nyanjit.Builder, x, y nyanjit.Value) nyanjit.Value {
	mask := b.ConstBits(64, 0xffffffff)
	x0, x1 := b.And(x, mask), b.ShiftRight(x, 32)
	y0, y1 := b.And(y, mask), b.ShiftRight(y, 32)
	p00 := b.Mul(x0, y0)
	p01 := b.Mul(x0, y1)
	p10 := b.Mul(x1, y0)
	p11 := b.Mul(x1, y1)
	middle := b.Add(b.Add(b.ShiftRight(p00, 32), b.And(p01, mask)), b.And(p10, mask))
	return b.Add(b.Add(p11, b.ShiftRight(p01, 32)), b.Add(b.ShiftRight(p10, 32), b.ShiftRight(middle, 32)))
}
