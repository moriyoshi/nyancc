package frontend

import (
	"fmt"
	"math"
)

type floatingSpecial uint8

const (
	floatingInfinity floatingSpecial = iota
	floatingQuietNaN
	floatingSignalingNaN
)

// specialFloatBits encodes an infinity or a NaN with a canonical payload.
func specialFloatBits(typ CType, kind floatingSpecial) [2]uint64 {
	if typ.IsLongDouble() && typ.LongDouble == LongDoubleX87 {
		sig := uint64(1 << 63) // x87 stores the integer bit explicitly.
		if kind == floatingQuietNaN {
			sig |= 1 << 62
		} else if kind == floatingSignalingNaN {
			sig |= 1
		}
		return [2]uint64{sig, 0x7fff}
	}
	var bits [2]uint64
	word, exponent, quiet := 0, uint64(0x7ff0000000000000), uint64(1<<51)
	if typ.Width == 32 {
		exponent, quiet = 0x7f800000, 1<<22
	} else if typ.IsLongDouble() {
		word, exponent, quiet = 1, 0x7fff000000000000, 1<<47
	}
	bits[word] = exponent
	if kind == floatingQuietNaN {
		bits[word] |= quiet
	} else if kind == floatingSignalingNaN {
		bits[0] |= 1
	}
	return bits
}

func negateFloatBits(typ CType, bits [2]uint64) [2]uint64 {
	switch {
	case typ.Width == 32:
		bits[0] ^= 1 << 31
	case typ.LongDouble == LongDoubleX87:
		bits[1] ^= 1 << 15
	case typ.IsLongDouble():
		bits[1] ^= 1 << 63
	default:
		bits[0] ^= 1 << 63
	}
	return bits
}

func (p *intParser) specialFloatConstant(name string) (*IntExpression, error) {
	pos := p.Position()
	p.at++
	if err := p.expect("("); err != nil {
		return nil, err
	}
	if err := p.expect(")"); err != nil {
		return nil, err
	}
	typ := p.target.Double()
	switch name {
	case "__nyancc_inff", "__nyancc_nanf", "__nyancc_snanf":
		typ = TargetFloat
	case "__nyancc_infl", "__nyancc_nanl", "__nyancc_snanl":
		if _, err := targetLongDoublePrecision(p.target); err != nil {
			return nil, pos.Errorf("%v", err)
		}
		typ = LongDoubleType(p.target)
	}
	kind := floatingInfinity
	switch name {
	case "__nyancc_nan", "__nyancc_nanf", "__nyancc_nanl":
		kind = floatingQuietNaN
	case "__nyancc_snan", "__nyancc_snanf", "__nyancc_snanl":
		kind = floatingSignalingNaN
	}
	return p.postfixTail(scalarConstantExpr(wideArithmeticValue{typ: typ, bits: specialFloatBits(typ, kind)}))
}

func classifyNonfiniteFloat(value wideArithmeticValue) (kind floatingSpecial, negative, ok bool) {
	if !value.typ.IsFloating() {
		return 0, false, false
	}
	lo, hi := value.bits[0], value.bits[1]
	var fraction, quietBit uint64
	switch {
	case value.typ.Width == 32:
		if lo&0x7f800000 != 0x7f800000 {
			return 0, false, false
		}
		negative, fraction, quietBit = lo&(1<<31) != 0, lo&0x7fffff, 1<<22
	case value.typ.Width == 64:
		if lo&0x7ff0000000000000 != 0x7ff0000000000000 {
			return 0, false, false
		}
		negative, fraction, quietBit = lo>>63 != 0, lo&0xfffffffffffff, 1<<51
	case value.typ.LongDouble == LongDoubleX87:
		if hi&0x7fff != 0x7fff {
			return 0, false, false
		}
		negative, fraction, quietBit = hi&(1<<15) != 0, lo^(1<<63), 1<<62
	default:
		if (hi>>48)&0x7fff != 0x7fff {
			return 0, false, false
		}
		negative, fraction, quietBit = hi>>63 != 0, hi&0xffffffffffff, 1<<47
		if lo != 0 {
			fraction |= 1
		}
	}
	switch {
	case fraction == 0:
		return floatingInfinity, negative, true
	case fraction&quietBit != 0:
		return floatingQuietNaN, negative, true
	default:
		return floatingSignalingNaN, negative, true
	}
}

// nonfiniteFloatValue extracts only NaN or infinity. Finite wide values
// stay in the exact arithmetic path to avoid intermediate rounding.
func nonfiniteFloatValue(value wideArithmeticValue) (float64, bool) {
	kind, negative, ok := classifyNonfiniteFloat(value)
	if !ok {
		return 0, false
	}
	f := math.Inf(1)
	if kind != floatingInfinity {
		f = math.Copysign(math.NaN(), 1)
	}
	if negative {
		f = -f
	}
	return f, true
}

// floatingValueBits is used for nonfinite arithmetic and signed zero.
func floatingValueBits(value float64, typ CType) [2]uint64 {
	if typ.Width == 32 {
		return [2]uint64{uint64(math.Float32bits(float32(value)))}
	}
	if !typ.IsLongDouble() {
		return [2]uint64{math.Float64bits(value)}
	}
	var bits [2]uint64
	if math.IsNaN(value) {
		bits = specialFloatBits(typ, floatingQuietNaN)
	} else if math.IsInf(value, 0) {
		bits = specialFloatBits(typ, floatingInfinity)
	}
	if math.Signbit(value) {
		bits = negateFloatBits(typ, bits)
	}
	return bits
}

// When one operand is nonfinite, the exact magnitude of any finite
// operand cannot affect the result. Callers may use signed unit values
// and signed zeros to represent finite long doubles in this path.
func foldNonfiniteFloatOperation(op string, a, b float64, typ CType) ([2]uint64, error) {
	nan := math.IsNaN(a) || math.IsNaN(b)
	infA, infB := math.IsInf(a, 0), math.IsInf(b, 0)
	opposite := math.Signbit(a) != math.Signbit(b)
	switch op {
	case "<":
		return [2]uint64{constantBoolean(!nan && a < b)}, nil
	case "<=":
		return [2]uint64{constantBoolean(!nan && a <= b)}, nil
	case ">":
		return [2]uint64{constantBoolean(!nan && a > b)}, nil
	case ">=":
		return [2]uint64{constantBoolean(!nan && a >= b)}, nil
	case "==":
		return [2]uint64{constantBoolean(!nan && a == b)}, nil
	case "!=":
		return [2]uint64{constantBoolean(nan || a != b)}, nil
	}
	// Resolve nonfinite arithmetic without performing invalid operations on
	// the Go thread running the compiler.
	result := math.NaN()
	if !nan {
		switch op {
		case "+", "-":
			if op == "-" {
				b, opposite = -b, !opposite
			}
			if !infA {
				result = b
			} else if !infB || !opposite {
				result = a
			}
		case "*", "/":
			switch {
			case op == "*" && (a == 0 || b == 0), op == "/" && infA && infB, op == "/" && a == 0 && b == 0:
			case op == "/" && infB:
				result = 0
			default:
				result = math.Inf(1)
			}
			if opposite {
				result = -result
			}
		default:
			return [2]uint64{}, fmt.Errorf("invalid floating constant operator %q", op)
		}
	}
	return floatingValueBits(result, typ), nil
}
