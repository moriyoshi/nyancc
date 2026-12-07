package nyancc

import (
	"fmt"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/ir"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// gnuBuiltinExpression lowers the "gnu_builtin" expressions of
// internal/frontend/gnu_builtins.go: the bit counting built-ins, byte
// swapping and the frame queries.
func (l *intLowerer) gnuBuiltinExpression(expr *frontend.IntExpression) (nyanjit.Value, error) {
	b := l.b
	switch expr.Operation {
	case "frame_address":
		return l.addressWord(b.FrameAddress()), nil
	case "return_address":
		return l.addressWord(b.ReturnAddress()), nil
	}
	value, err := l.expression(expr.Left)
	if err != nil {
		return nyanjit.Value{}, err
	}
	width := uint8(expr.Left.Typ.MachineBits())
	switch expr.Operation {
	case "bswap":
		return b.ReverseBytes(value), nil
	case "clz", "ctz", "popcount", "parity", "ffs", "clrsb":
		var count nyanjit.Value
		switch expr.Operation {
		case "clz":
			count = b.LeadingZeros(value)
		case "ctz":
			count = b.TrailingZeros(value)
		case "popcount":
			count = b.OnesCount(value)
		case "parity":
			count = b.And(b.OnesCount(value), b.ConstBits(width, 1))
		case "ffs":
			// ctz + 1, or 0 for a zero argument.
			zero := b.CompareValue(value, ir.BranchEqual, b.ConstBits(width, 0))
			count = b.Mul(b.Add(b.TrailingZeros(value), b.ConstBits(width, 1)), b.Xor(zero, b.ConstBits(width, 1)))
		case "clrsb":
			// Leading redundant sign bits: clz of the value with its sign
			// bits cleared, minus the sign bit itself.
			folded := b.Xor(value, b.ShiftRightArithmetic(value, width-1))
			count = b.Sub(b.LeadingZeros(folded), b.ConstBits(width, 1))
		}
		return convertIntValue(b, count, expr.Left.Typ, expr.Typ), nil
	}
	return nyanjit.Value{}, fmt.Errorf("unsupported GNU built-in %q", expr.Operation)
}
