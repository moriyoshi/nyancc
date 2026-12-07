package nyancc

import (
	"fmt"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/ir"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func (l *intLowerer) complexPart(address nyanjit.Value, component frontend.CType, imaginary bool) nyanjit.Value {
	if imaginary {
		address = l.offsetAddress(address, component.Size())
	}
	if component.IsLongDouble() {
		return address
	}
	return l.b.LoadBits(address, uint8(component.MachineBits()))
}

func (l *intLowerer) makeComplex(component frontend.CType, real, imag nyanjit.Value) nyanjit.Value {
	address := l.newStackArea(2*component.Size(), component.Align())
	imaginary := l.offsetAddress(address, component.Size())
	if component.IsLongDouble() {
		l.copyRecord(address, real, component)
		l.copyRecord(imaginary, imag, component)
	} else {
		l.b.StoreBits(address, real)
		l.b.StoreBits(imaginary, imag)
	}
	return address
}

func (l *intLowerer) zeroReal(component frontend.CType) nyanjit.Value {
	if component.IsLongDouble() {
		return l.longDoubleConstant([2]uint64{})
	}
	return l.b.ConstBits(uint8(component.MachineBits()), 0)
}

func (l *intLowerer) convertComplex(value nyanjit.Value, from, to frontend.CType) (nyanjit.Value, error) {
	if to.IsBool() {
		return convertValue(l.b, value, from, to), nil
	}
	if from.Unqualified() == to.Unqualified() {
		return value, nil
	}
	if !to.IsComplex() {
		component := from.ComplexComponent()
		return l.convertValue(l.complexPart(value, component, false), component, to)
	}
	component := to.ComplexComponent()
	if !from.IsComplex() {
		real, err := l.convertValue(value, from, component)
		if err != nil {
			return nyanjit.Value{}, err
		}
		return l.makeComplex(component, real, l.zeroReal(component)), nil
	}
	fromComponent := from.ComplexComponent()
	real, err := l.convertValue(l.complexPart(value, fromComponent, false), fromComponent, component)
	if err != nil {
		return nyanjit.Value{}, err
	}
	imag, err := l.convertValue(l.complexPart(value, fromComponent, true), fromComponent, component)
	if err != nil {
		return nyanjit.Value{}, err
	}
	return l.makeComplex(component, real, imag), nil
}

func (l *intLowerer) complexConstructor(expr *frontend.IntExpression) (nyanjit.Value, error) {
	component := expr.Typ.ComplexComponent()
	var parts [2]nyanjit.Value
	for i, arg := range [2]*frontend.IntExpression{expr.Left, expr.Right} {
		value, err := l.expression(arg)
		if err != nil {
			return nyanjit.Value{}, err
		}
		parts[i], err = l.convertValue(value, arg.Typ, component)
		if err != nil {
			return nyanjit.Value{}, err
		}
	}
	return l.makeComplex(component, parts[0], parts[1]), nil
}

func (l *intLowerer) complexNegate(value nyanjit.Value, typ frontend.CType) nyanjit.Value {
	component := typ.ComplexComponent()
	real := l.negateReal(l.complexPart(value, component, false), component)
	imag := l.negateReal(l.complexPart(value, component, true), component)
	return l.makeComplex(component, real, imag)
}

func (l *intLowerer) complexLibraryExpression(expr *frontend.IntExpression) (nyanjit.Value, error) {
	value, err := l.expression(expr.Left)
	if err != nil {
		return nyanjit.Value{}, err
	}
	component := expr.Left.Typ.ComplexComponent()
	imag := l.complexPart(value, component, true)
	if expr.Op == "complex_cimag" {
		return imag, nil
	}
	real := l.complexPart(value, component, false)
	if expr.Op == "complex_conj" {
		return l.makeComplex(component, real, l.negateReal(imag, component)), nil
	}
	return l.projectComplex(value, real, imag, component), nil
}

// cproj maps any infinity to positive real infinity plus a signed imaginary
// zero. Inspect the representation so a NaN component cannot affect the test.
func (l *intLowerer) projectComplex(value, real, imag nyanjit.Value, component frontend.CType) nyanjit.Value {
	b := l.b
	var realInfinite, imagInfinite, infinity, signedZero nyanjit.Value
	if component.IsLongDouble() {
		sign := longDoubleSign(l.architecture)
		inf := [2]uint64{0, 0x7fff000000000000}
		if l.architecture == "amd64" {
			inf = [2]uint64{1 << 63, 0x7fff}
		}
		isInfinite := func(part nyanjit.Value) nyanjit.Value {
			low := b.Load64(part)
			high := b.And(b.Load64(l.offsetAddress(part, 8)), b.ConstBits(64, sign-1))
			equal := b.Or(b.Xor(low, b.ConstBits(64, inf[0])), b.Xor(high, b.ConstBits(64, inf[1])))
			return b.PredicateValue(b.IsZero(equal), 8)
		}
		realInfinite, imagInfinite = isInfinite(real), isInfinite(imag)
		infinity = l.longDoubleConstant(inf)
		signedZero = l.longDoubleConstant([2]uint64{})
		imagSign := b.And(b.Load64(l.offsetAddress(imag, 8)), b.ConstBits(64, sign))
		b.Store64(l.offsetAddress(signedZero, 8), imagSign)
	} else {
		width := uint8(component.MachineBits())
		sign := uint64(1) << (width - 1)
		bits := uint64(0x7ff0000000000000)
		if width == 32 {
			bits = 0x7f800000
		}
		infinity = b.ConstBits(width, bits)
		magnitude := b.ConstBits(width, sign-1)
		realInfinite = b.PredicateValue(b.Compare(b.And(real, magnitude), ir.BranchEqual, infinity), 8)
		imagInfinite = b.PredicateValue(b.Compare(b.And(imag, magnitude), ir.BranchEqual, infinity), 8)
		signedZero = b.And(imag, b.ConstBits(width, sign))
	}
	projected := l.makeComplex(component, infinity, signedZero)
	return b.Select(b.Or(realInfinite, imagInfinite), projected, value)
}

func (l *intLowerer) negateReal(value nyanjit.Value, typ frontend.CType) nyanjit.Value {
	if typ.IsLongDouble() {
		return l.negateLongDouble(value)
	}
	return l.b.FNeg(value)
}

func (l *intLowerer) convertComplexParts(value nyanjit.Value, from, component frontend.CType) (real, imag nyanjit.Value, err error) {
	if !from.IsComplex() {
		real, err = l.convertValue(value, from, component)
		return real, imag, err
	}
	base := from.ComplexComponent()
	real, err = l.convertValue(l.complexPart(value, base, false), base, component)
	if err != nil {
		return real, imag, err
	}
	imag, err = l.convertValue(l.complexPart(value, base, true), base, component)
	return real, imag, err
}

func (l *intLowerer) complexBinary(op string, result, leftType, rightType frontend.CType, left, right nyanjit.Value) (nyanjit.Value, error) {
	component := frontend.CommonArithmeticType(leftType, rightType).ComplexComponent()
	a, b, err := l.convertComplexParts(left, leftType, component)
	if err != nil {
		return nyanjit.Value{}, err
	}
	c, d, err := l.convertComplexParts(right, rightType, component)
	if err != nil {
		return nyanjit.Value{}, err
	}
	if op == "==" || op == "!=" {
		real := l.equalReal(a, c, component)
		var imaginary nyanjit.Value
		switch {
		case !leftType.IsComplex():
			imaginary = l.b.PredicateValue(l.zeroPredicate(d, component), 8)
		case !rightType.IsComplex():
			imaginary = l.b.PredicateValue(l.zeroPredicate(b, component), 8)
		default:
			imaginary = l.equalReal(b, d, component)
		}
		equal := l.b.And(real, imaginary)
		if op == "!=" {
			equal = l.b.Xor(equal, l.b.ConstBits(8, 1))
		}
		return l.b.CastUnsigned(equal, uint8(result.MachineBits())), nil
	}
	if (op == "*" && leftType.IsComplex() && rightType.IsComplex()) || (op == "/" && rightType.IsComplex()) {
		if !leftType.IsComplex() {
			b = l.zeroReal(component)
		}
		return l.callComplexArithmetic(op, component, a, b, c, d)
	}
	real, err := l.floatBinary(op, component, component, component, a, c)
	if err != nil {
		return nyanjit.Value{}, err
	}
	var imag nyanjit.Value
	switch op {
	case "+", "-":
		switch {
		case !rightType.IsComplex():
			imag = b
		case leftType.IsComplex():
			imag, err = l.floatBinary(op, component, component, component, b, d)
		case op == "-":
			imag = l.negateReal(d, component)
		default:
			imag = d
		}
	case "*":
		// A real operand has no imaginary term in the product.
		if leftType.IsComplex() {
			imag, err = l.floatBinary(op, component, component, component, b, c)
		} else {
			imag, err = l.floatBinary(op, component, component, component, a, d)
		}
	case "/":
		imag, err = l.floatBinary(op, component, component, component, b, c)
	default:
		return nyanjit.Value{}, fmt.Errorf("unsupported complex operator %q", op)
	}
	if err != nil {
		return nyanjit.Value{}, err
	}
	return l.makeComplex(component, real, imag), nil
}

func (l *intLowerer) equalReal(left, right nyanjit.Value, typ frontend.CType) nyanjit.Value {
	if typ.IsLongDouble() {
		return l.compareLongDouble("==", frontend.TargetBool, left, right)
	}
	if l.fenvAccess {
		return l.callFenv("==", typ, frontend.TargetBool, left, right)
	}
	return l.b.PredicateValue(l.b.FComparePredicate(left, ir.FloatEqual, right), 8)
}

func (l *intLowerer) callComplexArithmetic(op string, component frontend.CType, operands ...nyanjit.Value) (nyanjit.Value, error) {
	// Use the next wider format when it can hold every finite intermediate
	// product of the original operands. This covers cancellation after a
	// product would otherwise overflow, and products lost before a sum.
	workType := component
	if component.Width == 32 {
		workType = frontend.TargetDouble
	} else if component.Width == 64 {
		workType = frontend.LongDoubleType(frontend.TargetFor(l.architecture))
	}
	for i, operand := range operands {
		value, err := l.convertValue(operand, component, workType)
		if err != nil {
			return nyanjit.Value{}, err
		}
		operands[i] = value
	}
	if op == "*" && component.IsLongDouble() {
		return l.multiplyLongDoubleComplex(component, operands)
	}
	mode := "dc"
	switch {
	case workType.IsLongDouble() && l.architecture == "amd64":
		mode = "xc"
	case workType.IsLongDouble():
		mode = "tc"
	}
	operation := "mul"
	if op == "/" {
		operation = "div"
	}
	name := "__" + operation + mode + "3"
	types := []frontend.CType{workType, workType, workType, workType}
	result, err := l.callLibgcc(name, frontend.ComplexType(workType), types, operands)
	if err != nil {
		return nyanjit.Value{}, err
	}
	return l.convertValue(result, frontend.ComplexType(workType), frontend.ComplexType(component))
}
