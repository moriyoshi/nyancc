package nyancc

import (
	"fmt"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/ir"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func convertValue(b *nyanjit.Builder, value nyanjit.Value, from, to frontend.CType) nyanjit.Value {
	switch {
	case to.IsBool():
		return b.PredicateValue(zeroPredicate(b, value, from).Not(), uint8(to.Width))
	case from.IsFloating() && to.IsFloating():
		if from.Width == to.Width {
			return value
		}
		return b.FConvert(value, uint8(to.Width))
	case to.IsFloating():
		// The IR converts 32- or 64-bit integers to floating point. Widen
		// narrow bit-precise operands without changing their C result type.
		machine := frontend.TargetPromote(from)
		if machine.MachineBits() < 32 {
			machine = frontend.TargetIntType
			if from.Unsigned {
				machine = frontend.TargetUInt
			}
		}
		value = convertIntValue(b, value, from, machine)
		if machine.Unsigned {
			return b.FFromUnsigned(value, uint8(to.Width))
		}
		return b.FFromSigned(value, uint8(to.Width))
	case from.IsFloating():
		// NyanJIT converts into 32 or 64 integer bits. A representable
		// result for a narrower C integer type also fits the wider value.
		width := uint8(max(32, to.MachineBits()))
		if to.Unsigned {
			value = b.FToUnsigned(value, width)
		} else {
			value = b.FToSigned(value, width)
		}
		if uint8(to.MachineBits()) != width {
			value = b.CastUnsigned(value, uint8(to.MachineBits()))
		}
		return canonicalBitInt(b, value, to)
	default:
		return convertIntValue(b, value, from, to)
	}
}

func zeroPredicate(b *nyanjit.Builder, value nyanjit.Value, typ frontend.CType) nyanjit.Predicate {
	if typ.IsComplex() {
		component := typ.ComplexComponent()
		real := value
		imag := b.Add(value, b.ConstBits(64, uint64(component.Size())))
		if !component.IsLongDouble() {
			real = b.LoadBits(real, uint8(component.MachineBits()))
			imag = b.LoadBits(imag, uint8(component.MachineBits()))
		}
		realZero := b.PredicateValue(zeroPredicate(b, real, component), 8)
		imagZero := b.PredicateValue(zeroPredicate(b, imag, component), 8)
		return b.IsZero(b.And(realZero, imagZero)).Not()
	}
	if typ.IsLongDouble() && value.Bits() == 32 {
		// 386: 12 bytes, a 16-bit sign and exponent word after the significand.
		high := b.CastUnsigned(b.LoadBits(b.Add(value, b.ConstBits(32, 8)), 16), 64)
		magnitude := b.And(high, b.ConstBits(64, longDoubleFormatSign(typ.LongDouble)-1))
		return b.IsZero(b.Or(b.LoadBits(value, 64), magnitude))
	}
	if typ.IsLongDouble() {
		high := b.Load64(b.Add(value, b.ConstBits(64, 8)))
		magnitude := b.And(high, b.ConstBits(64, longDoubleFormatSign(typ.LongDouble)-1))
		return b.IsZero(b.Or(b.Load64(value), magnitude))
	}
	if typ.IsFloating() {
		return b.FComparePredicate(value, ir.FloatEqual, b.ConstBits(uint8(typ.Width), 0))
	}
	return b.IsZero(value)
}

func (l *intLowerer) floatBinary(op string, result, leftType, rightType frontend.CType, left, right nyanjit.Value) (nyanjit.Value, error) {
	if leftType.IsLongDouble() || rightType.IsLongDouble() {
		return l.longDoubleBinary(op, result, leftType, rightType, left, right)
	}
	b := l.b
	common := frontend.CommonArithmeticType(leftType, rightType)
	if l.usesFloatingEnvironment() {
		var err error
		left, err = l.convertValue(left, leftType, common)
		if err != nil {
			return nyanjit.Value{}, err
		}
		right, err = l.convertValue(right, rightType, common)
		if err != nil {
			return nyanjit.Value{}, err
		}
		switch op {
		case "<", "<=", ">", ">=":
			// The backend uses quiet comparisons. C ordering comparisons
			// raise invalid for quiet NaNs as well as signaling NaNs.
			l.raiseInvalidIf(b.Or(realNaN(b, left, common), realNaN(b, right, common)))
		}
		return l.callFenv(op, common, result, left, right), nil
	}
	left = convertValue(b, left, leftType, common)
	right = convertValue(b, right, rightType, common)
	switch op {
	case "+":
		return b.FAdd(left, right), nil
	case "-":
		return b.FSub(left, right), nil
	case "*":
		return b.FMul(left, right), nil
	case "/":
		return b.FDiv(left, right), nil
	}
	condition, ok := floatComparison(op)
	if !ok {
		return nyanjit.Value{}, fmt.Errorf("unsupported floating operator %q", op)
	}
	return b.PredicateValue(b.FComparePredicate(left, condition, right), uint8(result.Width)), nil
}

func floatComparison(op string) (ir.FloatCondition, bool) {
	switch op {
	case "==":
		return ir.FloatEqual, true
	case "!=":
		return ir.FloatNotEqual, true
	case "<":
		return ir.FloatLess, true
	case "<=":
		return ir.FloatLessEqual, true
	case ">":
		return ir.FloatGreater, true
	case ">=":
		return ir.FloatGreaterEqual, true
	default:
		return 0, false
	}
}

// callFloats says which arguments of a C call travel in floating point
// registers and the width of a floating point result (0, 32 or 64).
type callFloats struct {
	args   []bool
	signed []bool
	result uint8
}

// markSigned declares argument i a signed integer so the code generator
// extends it as the target's C ABI expects.
func (f *callFloats) markSigned(i int) {
	for len(f.signed) <= i {
		f.signed = append(f.signed, false)
	}
	f.signed[i] = true
}

func (f *callFloats) markArgument(i int) {
	for len(f.args) <= i {
		f.args = append(f.args, false)
	}
	f.args[i] = true
}

// signature describes a C call of args: float words where marked, unsigned
// words at the argument's width otherwise. The result is the float word, or
// one 64-bit unsigned word as CallC returns.
func (f callFloats) signature(args []nyanjit.Value) abi.Signature {
	sig := abi.Signature{Params: make([]abi.Word, len(args)), Results: []abi.Word{{Bits: 64}}}
	for i, arg := range args {
		sig.Params[i] = abi.Word{Bits: uint8(arg.Type().LaneBits)}
		if i < len(f.args) && f.args[i] {
			sig.Params[i].Kind = abi.WordFloat
		} else if i < len(f.signed) && f.signed[i] {
			sig.Params[i].Kind = abi.WordSigned
		}
	}
	if f.result != 0 {
		sig.Results[0] = abi.Word{Kind: abi.WordFloat, Bits: f.result}
	}
	return sig
}

func floatingResult(typ frontend.CType) callFloats {
	if typ.IsFloating() && !typ.IsLongDouble() {
		return callFloats{result: uint8(typ.Width)}
	}
	return callFloats{}
}

func functionFloats(fn *frontend.IntFunction) callFloats {
	return signatureFloats(&frontend.CFunctionType{Result: fn.Result, Params: fn.Params})
}

func signatureFloats(fn *frontend.CFunctionType) callFloats {
	passing := floatingResult(fn.Result)
	for i, param := range fn.Params {
		if param.Typ.IsFloating() && !param.Typ.IsLongDouble() {
			passing.markArgument(i)
		} else if signedNarrowInteger(param.Typ) {
			passing.markSigned(i)
		}
	}
	return passing
}

// wordSignature is the signature of a foreign helper taking n 64-bit unsigned
// words and returning one.
func wordSignature(n int) abi.Signature {
	params := make([]abi.Word, n)
	for i := range params {
		params[i] = abi.Word{Bits: 64}
	}
	return abi.Signature{Params: params, Results: []abi.Word{{Bits: 64}}}
}

// wordSignature32 is wordSignature for the 32-bit words of a 386 helper.
func wordSignature32(n int) abi.Signature {
	params := make([]abi.Word, n)
	for i := range params {
		params[i] = abi.Word{Bits: 32}
	}
	return abi.Signature{Params: params, Results: []abi.Word{{Bits: 32}}}
}

// entryWord is the word of a scalar C parameter or result at an entry
// boundary: a float word for float and double, otherwise an integer word of
// the machine width that is signed exactly for signed C integer types.
// Pointers are C addresses, not Go pointers, so they are unsigned words.
func entryWord(typ frontend.CType) abi.Word {
	bits := uint8(typ.MachineBits())
	switch {
	case typ.IsFloating() && !typ.IsLongDouble():
		return abi.Word{Kind: abi.WordFloat, Bits: bits}
	case typ.IsInteger() && !typ.IsBool() && !typ.Unsigned:
		return abi.Word{Kind: abi.WordSigned, Bits: bits}
	}
	return abi.Word{Bits: bits}
}

// entryResults lists the result words of a function returning typ. Void and
// memory values return nothing the signature describes (the lowering returns
// a placeholder word), so the list is nil and derived.
func entryResults(typ frontend.CType) []abi.Word {
	if typ.IsVoid() || typ.IsMemoryValue() {
		return nil
	}
	return []abi.Word{entryWord(typ)}
}

// entryParams lists the words of fn's declared parameters.
func entryParams(params []frontend.IntParameter) []abi.Word {
	words := make([]abi.Word, len(params))
	for i, param := range params {
		words[i] = entryWord(param.Typ)
	}
	return words
}

// signedNarrowInteger reports whether typ is a signed integer narrower than
// int, which C passes extended to int width.
func signedNarrowInteger(typ frontend.CType) bool {
	return typ.IsInteger() && !typ.IsBool() && !typ.Unsigned && typ.Width < frontend.TargetIntType.Width
}
