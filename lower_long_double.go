package nyancc

import (
	"fmt"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/ir"
	"github.com/nyanjit/nyancc/internal/frontend"
)

type longDoubleOperation struct {
	operator string
	from, to frontend.CType
}

func (l *intLowerer) longDoubleConstant(bits [2]uint64) nyanjit.Value {
	if l.ilp32() {
		address := l.newStackArea(12, 4)
		l.store64(address, l.b.ConstBits(64, bits[0]))
		l.b.StoreBits(l.offsetAddress(address, 8), l.b.ConstBits(32, bits[1]&0xffff))
		return address
	}
	address := l.newStackArea(16, 16)
	l.b.Store64(address, l.b.ConstBits(64, bits[0]))
	l.b.Store64(l.offsetAddress(address, 8), l.b.ConstBits(64, bits[1]))
	return address
}

func longDoubleSign(arch string) uint64 {
	return longDoubleFormatSign(frontend.TargetFor(arch).LongDouble)
}

// longDoubleFormatSign is the sign bit of the high word of a long double.
func longDoubleFormatSign(format frontend.LongDoubleFormat) uint64 {
	if format == frontend.LongDoubleX87 {
		return 1 << 15
	}
	return 1 << 63
}

// load64 and store64 move a 64-bit word at an address of the target's width
// (the Builder's Load64 and Store64 take the native one).
func (l *intLowerer) load64(address nyanjit.Value) nyanjit.Value {
	if l.ilp32() {
		return l.b.LoadBits(address, 64)
	}
	return l.b.Load64(address)
}

func (l *intLowerer) store64(address, value nyanjit.Value) {
	if l.ilp32() {
		l.b.StoreBits(address, value)
		return
	}
	l.b.Store64(address, value)
}

// longDoubleHigh is the sign and exponent word of a long double (the padding
// of the 16-byte x86 layout is zero, the 12-byte 386 one has none to load).
func (l *intLowerer) longDoubleHigh(value nyanjit.Value) nyanjit.Value {
	if l.ilp32() {
		return l.b.CastUnsigned(l.b.LoadBits(l.offsetAddress(value, 8), 16), 64)
	}
	return l.load64(l.offsetAddress(value, 8))
}

func (l *intLowerer) negateLongDouble(value nyanjit.Value) nyanjit.Value {
	b := l.b
	if l.ilp32() {
		dst := l.newStackArea(12, 4)
		l.store64(dst, l.load64(value))
		high := b.LoadBits(l.offsetAddress(value, 8), 32)
		b.StoreBits(l.offsetAddress(dst, 8), b.Xor(b.And(high, b.ConstBits(32, 0xffff)), b.ConstBits(32, 0x8000)))
		return dst
	}
	dst := l.newStackArea(16, 16)
	b.Store64(dst, b.Load64(value))
	high := b.Load64(l.offsetAddress(value, 8))
	b.Store64(l.offsetAddress(dst, 8), b.Xor(high, b.ConstBits(64, longDoubleSign(l.architecture))))
	return dst
}

func (l *intLowerer) castLongDouble(expr *frontend.IntExpression) (nyanjit.Value, error) {
	if !l.usesFloatingEnvironment() && expr.Typ.IsLongDouble() {
		if bits, err := frontend.FoldLongDoubleConstant(expr, expr.Typ); err == nil {
			return l.longDoubleConstant(bits), nil
		}
	} else if !l.usesFloatingEnvironment() && expr.Typ.IsArithmetic() {
		if bits, err := frontend.EvaluateArithmeticConstant(expr); err == nil {
			return scalarConstant(l.b, expr.Typ, bits), nil
		}
	}
	value, err := l.expression(expr.Left)
	if err != nil || expr.Typ.IsVoid() {
		return value, err
	}
	return l.convertValue(value, expr.Left.Typ, expr.Typ)
}

func (l *intLowerer) convertValue(value nyanjit.Value, from, to frontend.CType) (nyanjit.Value, error) {
	if l.fenvAccess && to.IsBool() && (from.IsFloating() || from.IsComplex()) {
		return l.b.PredicateValue(l.zeroPredicate(value, from).Not(), uint8(to.Width)), nil
	}
	if from.IsComplex() || to.IsComplex() {
		return l.convertComplex(value, from, to)
	}
	if from.IsLongDouble() == to.IsLongDouble() || to.IsBool() {
		if l.usesFloatingEnvironment() && !from.IsLongDouble() && (from.IsFloating() || to.IsFloating()) && fenvType(from) != fenvType(to) {
			return l.callFenv("cast", from, to, value), nil
		}
		return convertValue(l.b, value, from, to), nil
	}
	op := longDoubleOperation{operator: "cast", from: longDoubleRuntimeType(from), to: longDoubleRuntimeType(to)}
	if from.IsInteger() {
		value = convertValue(l.b, value, from, op.from)
	}
	converted, err := l.longDoubleRuntime(op, value)
	if err == nil && to.IsInteger() {
		converted = convertValue(l.b, converted, op.to, to)
	}
	return converted, err
}

func longDoubleRuntimeType(typ frontend.CType) frontend.CType {
	if !typ.IsInteger() {
		return typ.Unqualified()
	}
	if typ.Width <= 32 {
		if typ.Unsigned {
			return frontend.TargetUInt
		}
		return frontend.TargetIntType
	}
	if typ.Unsigned {
		return frontend.TargetULong
	}
	return frontend.TargetLong
}

func (l *intLowerer) longDoubleBinary(op string, result, leftType, rightType frontend.CType, left, right nyanjit.Value) (nyanjit.Value, error) {
	common := frontend.CommonArithmeticType(leftType, rightType)
	left, err := l.convertValue(left, leftType, common)
	if err != nil {
		return nyanjit.Value{}, err
	}
	right, err = l.convertValue(right, rightType, common)
	if err != nil {
		return nyanjit.Value{}, err
	}
	if _, compare := floatComparison(op); compare {
		return l.compareLongDouble(op, result, left, right), nil
	}
	return l.longDoubleRuntime(longDoubleOperation{operator: op, from: common, to: common}, left, right)
}

func (l *intLowerer) compareLongDouble(op string, result frontend.CType, left, right nyanjit.Value) nyanjit.Value {
	b := l.b
	boolean := func(p nyanjit.Predicate) nyanjit.Value { return b.PredicateValue(p, 8) }
	leftLo, rightLo := l.load64(left), l.load64(right)
	leftHi := l.longDoubleHigh(left)
	rightHi := l.longDoubleHigh(right)
	sign := b.ConstBits(64, longDoubleSign(l.architecture))
	leftNeg := boolean(b.IsZero(b.And(leftHi, sign)).Not())
	rightNeg := boolean(b.IsZero(b.And(rightHi, sign)).Not())
	mask := b.ConstBits(64, longDoubleSign(l.architecture)-1)
	leftHi, rightHi = b.And(leftHi, mask), b.And(rightHi, mask)
	leftZero := boolean(b.IsZero(b.Or(leftHi, leftLo)))
	rightZero := boolean(b.IsZero(b.Or(rightHi, rightLo)))
	sameSign := boolean(b.Compare(leftNeg, ir.BranchEqual, rightNeg))
	highEqual := boolean(b.Compare(leftHi, ir.BranchEqual, rightHi))
	lowEqual := boolean(b.Compare(leftLo, ir.BranchEqual, rightLo))
	equal := b.Or(b.And(leftZero, rightZero), b.And(sameSign, b.And(highEqual, lowEqual)))
	leftNaN := l.longDoubleIsNaN(leftLo, leftHi)
	rightNaN := l.longDoubleIsNaN(rightLo, rightHi)
	unordered := b.Or(leftNaN, rightNaN)
	if l.fenvAccess {
		invalid := unordered
		if op == "==" || op == "!=" {
			leftPayload, rightPayload, quiet := leftHi, rightHi, uint64(1)<<47
			if l.architecture == "amd64" || l.ilp32() {
				leftPayload, rightPayload, quiet = leftLo, rightLo, 1<<62
			}
			leftSignaling := b.And(leftNaN, boolean(b.IsZero(b.And(leftPayload, b.ConstBits(64, quiet)))))
			rightSignaling := b.And(rightNaN, boolean(b.IsZero(b.And(rightPayload, b.ConstBits(64, quiet)))))
			invalid = b.Or(leftSignaling, rightSignaling)
		}
		l.raiseInvalidIf(invalid)
	}
	ordered := boolean(b.IsZero(unordered))
	if op == "==" || op == "!=" {
		value := b.And(equal, ordered)
		if op == "!=" {
			value = boolean(b.IsZero(value))
		}
		return b.CastUnsigned(value, uint8(result.MachineBits()))
	}
	loLess := boolean(b.Compare(leftLo, ir.BranchBelow, rightLo))
	hiLess := boolean(b.Compare(leftHi, ir.BranchBelow, rightHi))
	absLess := b.Select(highEqual, loLess, hiLess)
	less := b.Select(sameSign, b.Xor(absLess, leftNeg), leftNeg)
	unequal := boolean(b.IsZero(equal))
	less = b.And(less, unequal)
	var value nyanjit.Value
	switch op {
	case "<":
		value = less
	case "<=":
		value = b.Or(less, equal)
	case ">":
		value = b.And(unequal, boolean(b.IsZero(less)))
	case ">=":
		value = boolean(b.IsZero(less))
	}
	return b.CastUnsigned(b.And(value, ordered), uint8(result.MachineBits()))
}

// high has already had its sign and any object padding removed.
func (l *intLowerer) longDoubleIsNaN(low, high nyanjit.Value) nyanjit.Value {
	b := l.b
	if l.architecture == "amd64" || l.ilp32() {
		allExponent := b.Compare(high, ir.BranchEqual, b.ConstBits(64, 0x7fff))
		hasPayload := b.Compare(low, ir.BranchNotEqual, b.ConstBits(64, 1<<63))
		return b.And(b.PredicateValue(allExponent, 8), b.PredicateValue(hasPayload, 8))
	}
	allExponent := b.Compare(b.ShiftRight(high, 48), ir.BranchEqual, b.ConstBits(64, 0x7fff))
	fraction := b.Or(b.And(high, b.ConstBits(64, (1<<48)-1)), low)
	return b.And(b.PredicateValue(allExponent, 8), b.PredicateValue(b.IsZero(fraction).Not(), 8))
}

func (l *intLowerer) longDoubleRuntime(op longDoubleOperation, args ...nyanjit.Value) (nyanjit.Value, error) {
	switch l.architecture {
	case "amd64":
		defer l.endFenvRound(l.beginFenvRound())
		return l.callLongDoubleAMD64(op, args), nil
	case "arm64":
		return l.callLongDoubleARM64(op, args)
	case "386":
		return l.callLongDouble386(op, args), nil
	default:
		return nyanjit.Value{}, fmt.Errorf("long double operations are unsupported on %s", l.architecture)
	}
}
