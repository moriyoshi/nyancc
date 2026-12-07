package nyancc

import (
	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/ir"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// multiplyLongDoubleComplex scales components whose intermediate products
// might overflow or underflow. Nonfinite operands retain libgcc's special cases.
func (l *intLowerer) multiplyLongDoubleComplex(t frontend.CType, x []nyanjit.Value) (nyanjit.Value, error) {
	b := l.b
	exponent := func(v nyanjit.Value) nyanjit.Value {
		hi := b.Load64(l.offsetAddress(v, 8))
		if l.architecture != "amd64" {
			hi = b.ShiftRight(hi, 48)
		}
		return b.And(hi, b.ConstBits(64, 0x7fff))
	}
	var e [4]nyanjit.Value
	finite := b.ConstBits(8, 1)
	for i := range x {
		e[i] = exponent(x[i])
		finite = b.And(finite, b.PredicateValue(b.Compare(e[i], ir.BranchNotEqual, b.ConstBits(64, 0x7fff)), 8))
	}
	risky := func(i, j int) nyanjit.Value {
		// With bias 16383, sums below 49147 bound each product below
		// 2^16382, leaving room for the other term in this component.
		return b.PredicateValue(b.Compare(b.Add(e[i], e[j]), ir.BranchAboveEqual, b.ConstBits(64, 49147)), 8)
	}
	realRisk := b.Or(risky(0, 2), risky(1, 3))
	imagRisk := b.Or(risky(0, 3), risky(1, 2))
	small := func(i, j int) nyanjit.Value {
		// Require both terms to be small before scaling the sum back down;
		// this avoids reducing the precision of a much larger term.
		return b.PredicateValue(b.Compare(b.Add(e[i], e[j]), ir.BranchBelowEqual, b.ConstBits(64, 16384)), 8)
	}
	realSmall := b.And(small(0, 2), small(1, 3))
	imagSmall := b.And(small(0, 3), small(1, 2))
	useScaled := b.And(finite, b.Or(b.Or(realRisk, imagRisk), b.Or(realSmall, imagSmall)))
	fallback, done := b.NewLabel(), b.NewLabel()
	result := l.newStackArea(2*t.Size(), t.Align())
	b.Branch(b.IsZero(useScaled), fallback)
	quarterBits, fourBits := [2]uint64{0, 0x3ffd000000000000}, [2]uint64{0, 0x4001000000000000}
	if l.architecture == "amd64" {
		quarterBits, fourBits = [2]uint64{1 << 63, 0x3ffd}, [2]uint64{1 << 63, 0x4001}
	}
	quarter, four := l.longDoubleConstant(quarterBits), l.longDoubleConstant(fourBits)
	binary := func(op string, a, c nyanjit.Value) (nyanjit.Value, error) {
		return l.longDoubleBinary(op, t, t, t, a, c)
	}
	component := func(i, j, k, m int, op string, risk, tiny nyanjit.Value, dst nyanjit.Value) error {
		notLarge, ordinary, end := b.NewLabel(), b.NewLabel(), b.NewLabel()
		b.Branch(b.IsZero(risk), notLarge)
		product := func(i, j int) (nyanjit.Value, error) {
			// Scaling the larger factor avoids losing a small factor to underflow.
			first := b.PredicateValue(b.Compare(e[i], ir.BranchAboveEqual, e[j]), 8)
			large, small := b.Select(first, x[i], x[j]), b.Select(first, x[j], x[i])
			scaled, err := binary("*", large, quarter)
			if err != nil {
				return nyanjit.Value{}, err
			}
			return binary("*", scaled, small)
		}
		p, err := product(i, j)
		if err != nil {
			return err
		}
		q, err := product(k, m)
		if err != nil {
			return err
		}
		sum, err := binary(op, p, q)
		if err != nil {
			return err
		}
		value, err := binary("*", sum, four)
		if err != nil {
			return err
		}
		l.copyRecord(dst, value, t)
		b.Jump(end)
		b.Bind(notLarge)
		b.Branch(b.IsZero(tiny), ordinary)
		upProduct := func(i, j int) (nyanjit.Value, error) {
			// Scaling a finite factor up is exact, unless it is near overflow.
			// Prefer the larger one, but choose its partner in that case.
			first := b.PredicateValue(b.Compare(e[i], ir.BranchAboveEqual, e[j]), 8)
			large, other := b.Select(first, x[i], x[j]), b.Select(first, x[j], x[i])
			largeExp := b.Select(first, e[i], e[j])
			safe := b.PredicateValue(b.Compare(largeExp, ir.BranchBelow, b.ConstBits(64, 32765)), 8)
			factor, partner := b.Select(safe, large, other), b.Select(safe, other, large)
			scaled, err := binary("*", factor, four)
			if err != nil {
				return nyanjit.Value{}, err
			}
			return binary("*", scaled, partner)
		}
		p, err = upProduct(i, j)
		if err != nil {
			return err
		}
		q, err = upProduct(k, m)
		if err != nil {
			return err
		}
		sum, err = binary(op, p, q)
		if err != nil {
			return err
		}
		value, err = binary("*", sum, quarter)
		if err != nil {
			return err
		}
		l.copyRecord(dst, value, t)
		b.Jump(end)
		b.Bind(ordinary)
		p, err = binary("*", x[i], x[j])
		if err != nil {
			return err
		}
		q, err = binary("*", x[k], x[m])
		if err != nil {
			return err
		}
		value, err = binary(op, p, q)
		if err != nil {
			return err
		}
		l.copyRecord(dst, value, t)
		b.Jump(end)
		b.Bind(end)
		return nil
	}
	if err := component(0, 2, 1, 3, "-", realRisk, realSmall, result); err != nil {
		return nyanjit.Value{}, err
	}
	if err := component(0, 3, 1, 2, "+", imagRisk, imagSmall, l.offsetAddress(result, t.Size())); err != nil {
		return nyanjit.Value{}, err
	}
	b.Jump(done)
	b.Bind(fallback)
	mode := "tc"
	if l.architecture == "amd64" {
		mode = "xc"
	}
	value, err := l.callLibgcc("__mul"+mode+"3", frontend.ComplexType(t), []frontend.CType{t, t, t, t}, x)
	if err != nil {
		return nyanjit.Value{}, err
	}
	l.copyRecord(result, value, frontend.ComplexType(t))
	b.Jump(done)
	b.Bind(done)
	return result, nil
}
