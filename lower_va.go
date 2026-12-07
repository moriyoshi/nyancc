package nyancc

import (
	"fmt"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/ir"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func (l *intLowerer) captureBase() nyanjit.Value {
	if l.vaCaptureArea != nil {
		return l.b.Load64(l.stackAddress(*l.vaCaptureArea))
	}
	return l.vaCapture
}

func (l *intLowerer) captureAddress(offset int) nyanjit.Value {
	base := l.captureBase()
	if offset >= vaCaptureSize {
		base = l.b.Load64(l.offsetAddress(base, vaCaptureStack))
		offset -= vaCaptureSize
	}
	return l.offsetAddress(base, offset)
}

func (l *intLowerer) readRecordParameter(dst nyanjit.Value, argument abiArgument, typ frontend.CType) {
	if argument.indirect {
		pointer := l.b.Load64(l.captureAddress(argument.parts[0].packed))
		l.copyRecord(dst, pointer, typ)
		return
	}
	for _, part := range argument.parts {
		l.copyObjectBytes(l.offsetAddress(dst, part.offset), l.captureAddress(part.packed), part.size)
	}
}

func (l *intLowerer) writeReturnRecord(src nyanjit.Value) {
	if l.incoming != nil {
		l.copyRecord(l.resultPointer(), src, l.result)
		return
	}
	dst := l.b.Load64(l.captureAddress(vaCaptureReturn))
	if l.capturePlan.result.memory {
		l.copyRecord(dst, src, l.result)
	} else {
		l.packRecord(dst, src, l.capturePlan.resultParts)
	}
}

func (l *intLowerer) variadicExpression(expr *frontend.IntExpression) (nyanjit.Value, error) {
	list, err := l.expression(expr.Left)
	if err != nil {
		return nyanjit.Value{}, err
	}
	if l.ilp32() {
		return l.variadic386(expr, list)
	}
	switch expr.Op {
	case "va_start":
		l.vaStart(list)
	case "va_copy":
		source, err := l.expression(expr.Right)
		if err != nil {
			return nyanjit.Value{}, err
		}
		l.copyRecord(list, source, *expr.Left.Typ.Elem)
	case "va_end":
		// Both native va_list layouts consist of plain values and pointers.
	case "va_arg":
		if expr.Typ.IsMemoryValue() {
			return l.vaRecordArg(list, expr.Typ)
		}
		return l.vaArg(list, expr.Typ), nil
	default:
		return nyanjit.Value{}, fmt.Errorf("unknown variadic operation %q", expr.Op)
	}
	return l.wordConst(0), nil
}

func (l *intLowerer) vaStart(list nyanjit.Value) {
	b := l.b
	capture := l.captureBase()
	stack := b.Load64(l.offsetAddress(capture, vaCaptureStack))
	stack = l.offsetAddress(stack, 8*l.vaFixed.stack)
	if l.architecture == "amd64" {
		b.Store32(list, b.ConstBits(32, uint64(8*l.vaFixed.gp)))
		b.Store32(l.offsetAddress(list, 4), b.ConstBits(32, uint64(48+16*l.vaFixed.fp)))
		b.Store64(l.offsetAddress(list, 8), stack)
		b.Store64(l.offsetAddress(list, 16), l.offsetAddress(capture, vaCaptureGP))
		return
	}
	b.Store64(list, stack)
	b.Store64(l.offsetAddress(list, 8), l.offsetAddress(capture, vaCaptureGP+8*8))
	b.Store64(l.offsetAddress(list, 16), l.offsetAddress(capture, vaCaptureFP+8*16))
	b.Store32(l.offsetAddress(list, 24), b.ConstBits(32, uint64(8*(l.vaFixed.gp-8))))
	b.Store32(l.offsetAddress(list, 28), b.ConstBits(32, uint64(16*(l.vaFixed.fp-8))))
}

func (l *intLowerer) vaArg(list nyanjit.Value, typ frontend.CType) nyanjit.Value {
	b := l.b
	var stackField, registerField, offsetField, registerStep int
	var lastOffset uint64
	condition := ir.BranchBelow
	signedOffset := l.architecture == "arm64"
	if signedOffset {
		condition = ir.BranchLess
		registerField, offsetField, registerStep = 8, 24, 8
		if typ.IsFloating() {
			registerField, offsetField, registerStep = 16, 28, 16
		}
	} else {
		stackField, registerField, offsetField, registerStep = 8, 16, 0, 8
		lastOffset = 48
		if typ.IsFloating() {
			offsetField, registerStep, lastOffset = 4, 16, 176
		}
	}
	offsetAddress := l.offsetAddress(list, offsetField)
	offset := b.Load32(offsetAddress)
	hasRegister := b.PredicateValue(b.Compare(offset, condition, b.ConstBits(32, lastOffset)), 32)
	stackAddress := l.offsetAddress(list, stackField)
	stack := b.Load64(stackAddress)
	registers := b.Load64(l.offsetAddress(list, registerField))
	widenedOffset := b.CastUnsigned(offset, 64)
	if signedOffset {
		widenedOffset = b.ShiftRightArithmetic(b.ShiftLeft(widenedOffset, 32), 32)
	}
	argument := b.Select(hasRegister, b.Add(registers, widenedOffset), stack)
	advancedOffset := b.Add(offset, b.ConstBits(32, uint64(registerStep)))
	b.Store32(offsetAddress, b.Select(hasRegister, advancedOffset, offset))
	b.Store64(stackAddress, b.Select(hasRegister, stack, l.offsetAddress(stack, 8)))
	value := b.LoadBits(argument, uint8(typ.MachineBits()))
	return canonicalBitInt(b, value, typ)
}
