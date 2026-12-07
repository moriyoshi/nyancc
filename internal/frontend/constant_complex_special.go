package frontend

import (
	"math"
	"math/big"
)

// specialComplexArithmetic folds complex * and / when an operand component is
// an infinity, a NaN or a divisor of zero, following the recovery of Annex G.5.1 the way libgcc's
// __mul?c3 and __div?c3 do at run time. The component arithmetic is IEEE
// arithmetic in the component format (xfloat: round to nearest at the format's
// precision, overflow to infinity at its largest finite value), because
// whether a product overflows decides whether the recovery runs: 1.5e500L is
// finite in the x87 and binary128 formats, so a product of it with 1e300L
// must not be treated as an overflow. With a non-finite operand every component
// of the result is infinite, NaN or zero. It reports false when no operand is
// non-finite or the result is not representable that way, and the exact-rational
// path applies.
func specialComplexArithmetic(op string, a, b complexConstant, typ CType) (complexConstant, bool) {
	ct := typ.ComplexComponent()
	f := xfmtOf(ct)
	var in [4]xfloat
	special := false
	for i, v := range []wideArithmeticValue{a.real, a.imag, b.real, b.imag} {
		if nf, ok := nonfiniteFloatValue(v); ok {
			special = true
			switch {
			case math.IsNaN(nf):
				in[i] = xfloat{nan: true}
			default:
				in[i] = xfloat{f: new(big.Float).SetInf(nf < 0)}
			}
			continue
		}
		r, negZero, err := wideRat(v)
		if err != nil {
			return complexConstant{}, false
		}
		x := new(big.Float).SetPrec(f.prec).SetMode(big.ToNearestEven).SetRat(r)
		if r.Sign() == 0 && negZero {
			x.Neg(x)
		}
		in[i] = f.round(xfloat{f: x})
	}
	if op == "/" && in[2].isZero() && in[3].isZero() {
		special = true // division by a complex zero is not an error: G.5.1
	}
	if !special {
		return complexConstant{}, false
	}
	var x, y xfloat
	if op == "*" {
		x, y = f.mulComplex(in[0], in[1], in[2], in[3])
	} else {
		x, y = f.divComplex(in[0], in[1], in[2], in[3])
	}
	out := complexConstant{typ: typ}
	for i, r := range []xfloat{x, y} {
		var g float64
		switch {
		case r.nan:
			g = math.NaN()
		case r.f.IsInf():
			g = math.Inf(r.f.Sign())
		case r.f.Sign() == 0:
			g = 0
			if r.f.Signbit() {
				g = math.Copysign(0, -1)
			}
		default:
			return complexConstant{}, false
		}
		v := wideArithmeticValue{typ: ct, bits: floatingValueBits(g, ct)}
		if i == 0 {
			out.real = v
		} else {
			out.imag = v
		}
	}
	return out, true
}

// xfloat is an IEEE value of a component format: a NaN, or a big.Float that
// may be infinite or a signed zero.
type xfloat struct {
	nan bool
	f   *big.Float
}

func (a xfloat) isNaN() bool  { return a.nan }
func (a xfloat) isInf() bool  { return !a.nan && a.f.IsInf() }
func (a xfloat) isZero() bool { return !a.nan && !a.f.IsInf() && a.f.Sign() == 0 }
func (a xfloat) finite() bool { return !a.nan && !a.f.IsInf() }
func (a xfloat) neg() bool    { return !a.nan && a.f.Signbit() }

// xfmt is the precision and the largest finite value of a component type.
type xfmt struct {
	prec uint
	max  *big.Float
}

func xfmtOf(ct CType) xfmt {
	switch {
	case ct.IsLongDouble():
		prec := uint(113)
		if ct.LongDouble == LongDoubleX87 {
			prec = 64
		}
		// (2 - 2^(1-prec)) * 2^16383
		m := new(big.Float).SetPrec(prec).SetMantExp(big.NewFloat(1), 1)
		m.Sub(m, new(big.Float).SetMantExp(big.NewFloat(1), 1-int(prec)))
		return xfmt{prec, m.SetMantExp(m, 16383)}
	case ct.Width == 32:
		return xfmt{24, new(big.Float).SetFloat64(math.MaxFloat32)}
	}
	return xfmt{53, new(big.Float).SetFloat64(math.MaxFloat64)}
}

// round overflows a finite result beyond the largest finite value to infinity.
func (f xfmt) round(a xfloat) xfloat {
	if a.nan || a.f.IsInf() {
		return a
	}
	if new(big.Float).Abs(a.f).Cmp(f.max) > 0 {
		return xfloat{f: new(big.Float).SetInf(a.f.Signbit())}
	}
	return a
}

func (f xfmt) fresh() *big.Float {
	return new(big.Float).SetPrec(f.prec).SetMode(big.ToNearestEven)
}

func (f xfmt) mul(a, b xfloat) xfloat {
	if a.nan || b.nan || a.isInf() && b.isZero() || a.isZero() && b.isInf() {
		return xfloat{nan: true}
	}
	return f.round(xfloat{f: f.fresh().Mul(a.f, b.f)})
}

func (f xfmt) negate(a xfloat) xfloat {
	if a.nan {
		return a
	}
	return xfloat{f: f.fresh().Neg(a.f)}
}

func (f xfmt) add(a, b xfloat) xfloat {
	if a.nan || b.nan || a.isInf() && b.isInf() && a.neg() != b.neg() {
		return xfloat{nan: true}
	}
	return f.round(xfloat{f: f.fresh().Add(a.f, b.f)})
}

func (f xfmt) sub(a, b xfloat) xfloat { return f.add(a, f.negate(b)) }

func (f xfmt) div(a, b xfloat) xfloat {
	if a.nan || b.nan || a.isInf() && b.isInf() || a.isZero() && b.isZero() {
		return xfloat{nan: true}
	}
	return f.round(xfloat{f: f.fresh().Quo(a.f, b.f)})
}

func (f xfmt) lit(v float64) xfloat {
	if math.IsNaN(v) {
		return xfloat{nan: true}
	}
	if math.IsInf(v, 0) {
		return xfloat{f: f.fresh().SetInf(v < 0)}
	}
	return xfloat{f: f.fresh().SetFloat64(v)}
}

// copysign returns |a| with the sign of b (a NaN keeps being a NaN).
func (f xfmt) copysign(a, b xfloat) xfloat {
	if a.nan {
		return a
	}
	x := f.fresh().Abs(a.f)
	if b.neg() {
		x.Neg(x)
	}
	return xfloat{f: x}
}

// infIf is copysign(cond ? 1 : 0, sign).
func (f xfmt) infIf(cond bool, sign xfloat) xfloat {
	if cond {
		return f.copysign(f.lit(1), sign)
	}
	return f.copysign(f.lit(0), sign)
}

// absLess reports |a| < |b| for non-NaN operands.
func absLess(a, b xfloat) bool {
	return new(big.Float).Abs(a.f).Cmp(new(big.Float).Abs(b.f)) < 0
}

func (f xfmt) mulComplex(a, b, c, d xfloat) (x, y xfloat) {
	ac, bd, ad, bc := f.mul(a, c), f.mul(b, d), f.mul(a, d), f.mul(b, c)
	x, y = f.sub(ac, bd), f.add(ad, bc)
	if !x.isNaN() || !y.isNaN() {
		return
	}
	recalc := false
	if a.isInf() || b.isInf() {
		a, b = f.infIf(a.isInf(), a), f.infIf(b.isInf(), b)
		if c.isNaN() {
			c = f.lit(0)
		}
		if d.isNaN() {
			d = f.lit(0)
		}
		recalc = true
	}
	if c.isInf() || d.isInf() {
		c, d = f.infIf(c.isInf(), c), f.infIf(d.isInf(), d)
		if a.isNaN() {
			a = f.lit(0)
		}
		if b.isNaN() {
			b = f.lit(0)
		}
		recalc = true
	}
	if !recalc && (ac.isInf() || bd.isInf() || ad.isInf() || bc.isInf()) {
		for _, p := range []*xfloat{&a, &b, &c, &d} {
			if p.isNaN() {
				*p = f.lit(0)
			}
		}
		recalc = true
	}
	if recalc {
		inf := f.lit(math.Inf(1))
		x = f.mul(inf, f.sub(f.mul(a, c), f.mul(b, d)))
		y = f.mul(inf, f.add(f.mul(a, d), f.mul(b, c)))
	}
	return
}

func (f xfmt) divComplex(a, b, c, d xfloat) (x, y xfloat) {
	if !c.isNaN() && !d.isNaN() && absLess(c, d) {
		ratio := f.div(c, d)
		denom := f.add(f.mul(c, ratio), d)
		x, y = f.div(f.add(f.mul(a, ratio), b), denom), f.div(f.sub(f.mul(b, ratio), a), denom)
	} else {
		ratio := f.div(d, c)
		denom := f.add(f.mul(d, ratio), c)
		x, y = f.div(f.add(f.mul(b, ratio), a), denom), f.div(f.sub(b, f.mul(a, ratio)), denom)
	}
	if !x.isNaN() || !y.isNaN() {
		return
	}
	finite := func(v xfloat) bool { return v.finite() }
	zero := f.lit(0)
	switch {
	case c.isZero() && d.isZero() && (!a.isNaN() || !b.isNaN()):
		inf := f.copysign(f.lit(math.Inf(1)), c)
		x, y = f.mul(inf, a), f.mul(inf, b)
	case (a.isInf() || b.isInf()) && finite(c) && finite(d):
		a, b = f.infIf(a.isInf(), a), f.infIf(b.isInf(), b)
		inf := f.lit(math.Inf(1))
		x = f.mul(inf, f.add(f.mul(a, c), f.mul(b, d)))
		y = f.mul(inf, f.sub(f.mul(b, c), f.mul(a, d)))
	case (c.isInf() || d.isInf()) && finite(a) && finite(b):
		c, d = f.infIf(c.isInf(), c), f.infIf(d.isInf(), d)
		x = f.mul(zero, f.add(f.mul(a, c), f.mul(b, d)))
		y = f.mul(zero, f.sub(f.mul(b, c), f.mul(a, d)))
	}
	return
}
