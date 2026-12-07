package frontend

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

// long double uses an explicit integer bit on x86 and an implicit one on ARM.
func longDoublePrecision(format LongDoubleFormat) (uint, error) {
	switch format {
	case LongDoubleX87:
		return 64, nil
	case LongDoubleBinary128:
		return 113, nil
	}
	return 0, fmt.Errorf("unsupported long double format")
}

// targetLongDoublePrecision is longDoublePrecision for a target; the error
// names the architecture.
func targetLongDoublePrecision(target Target) (uint, error) {
	if !target.HasLongDouble() {
		return 0, fmt.Errorf("unsupported long double architecture %q", target.Arch)
	}
	return longDoublePrecision(target.LongDouble)
}

// EncodeLongDouble rounds an exact finite value to the target's native format.
// The returned words are the little-endian 16-byte object representation.
func EncodeLongDouble(value *big.Rat, negativeZero bool, format LongDoubleFormat, modes ...FenvRounding) ([2]uint64, error) {
	mode := roundingMode(modes)
	var out [2]uint64
	p, err := longDoublePrecision(format)
	if err != nil {
		return out, err
	}
	if value == nil {
		return out, fmt.Errorf("nil long double value")
	}
	neg := value.Sign() < 0 || value.Sign() == 0 && negativeZero
	if neg {
		if format == LongDoubleX87 {
			out[1] = 1 << 15
		} else {
			out[1] = 1 << 63
		}
	}
	if value.Sign() == 0 {
		return out, nil
	}
	n := new(big.Int).Abs(value.Num())
	d := value.Denom()
	// e is floor(log2(n/d)).
	e := n.BitLen() - d.BitLen()
	if e >= 0 {
		if n.Cmp(new(big.Int).Lsh(new(big.Int).Set(d), uint(e))) < 0 {
			e--
		}
	} else if new(big.Int).Lsh(new(big.Int).Set(n), uint(-e)).Cmp(d) < 0 {
		e--
	}
	if e > 16383 {
		if overflowFinite(mode, neg) {
			if format == LongDoubleX87 {
				out[0] = ^uint64(0)
				out[1] |= 0x7ffe
			} else {
				out[0] = ^uint64(0)
				out[1] |= 0x7ffeffffffffffff
			}
			return out, nil
		}
		return longDoubleInfinity(out, format), nil
	}
	// Subnormals and normals share the same rounding machinery.
	shift := int(p) - 1 - e
	if e < -16382 {
		shift = int(p) - 1 + 16382
	}
	num := new(big.Int).Set(n)
	den := new(big.Int).Set(d)
	if shift >= 0 {
		num.Lsh(num, uint(shift))
	} else {
		den.Lsh(den, uint(-shift))
	}
	q, r := new(big.Int), new(big.Int)
	q.QuoRem(num, den, r)
	cmp := new(big.Int).Lsh(r, 1).Cmp(den)
	if roundIncrement(mode, neg, r.Sign() != 0, cmp, q.Bit(0) != 0) {
		q.Add(q, big.NewInt(1))
	}
	if e < -16382 {
		e = -16382
		if q.BitLen() < int(p) {
			e = -16383
		}
	} else if q.BitLen() > int(p) {
		q.Rsh(q, 1)
		e++
	}
	if e > 16383 {
		if overflowFinite(mode, neg) {
			if format == LongDoubleX87 {
				out[0] = ^uint64(0)
				out[1] |= 0x7ffe
			} else {
				out[0] = ^uint64(0)
				out[1] |= 0x7ffeffffffffffff
			}
			return out, nil
		}
		return longDoubleInfinity(out, format), nil
	}
	exp := uint64(0)
	if e >= -16382 {
		exp = uint64(e + 16383)
	}
	if format == LongDoubleX87 {
		out[0] = q.Uint64()
		out[1] |= exp
	} else {
		if exp != 0 {
			q.SetBit(q, int(p)-1, 0)
		}
		out[0] = q.Uint64()
		out[1] |= new(big.Int).Rsh(q, 64).Uint64() | exp<<48
	}
	return out, nil
}

// DecodeLongDouble rejects infinities, NaNs, and unsupported x87 encodings.
func DecodeLongDouble(bits [2]uint64, format LongDoubleFormat) (*big.Rat, bool, error) {
	p, err := longDoublePrecision(format)
	if err != nil {
		return nil, false, err
	}
	var neg bool
	var exp uint64
	var sig *big.Int
	if format == LongDoubleX87 {
		neg = bits[1]&(1<<15) != 0
		exp = bits[1] & 0x7fff
		sig = new(big.Int).SetUint64(bits[0])
		if exp != 0 && exp != 0x7fff && sig.Bit(63) == 0 || exp == 0 && sig.Bit(63) != 0 {
			return nil, false, fmt.Errorf("invalid x87 long double encoding")
		}
	} else {
		neg = bits[1]>>63 != 0
		exp = (bits[1] >> 48) & 0x7fff
		sig = new(big.Int).SetUint64(bits[1] & 0xffffffffffff)
		sig.Lsh(sig, 64)
		sig.Or(sig, new(big.Int).SetUint64(bits[0]))
		if exp != 0 && exp != 0x7fff {
			sig.SetBit(sig, 112, 1)
		}
	}
	if exp == 0x7fff {
		return nil, false, fmt.Errorf("non-finite long double")
	}
	if sig.Sign() == 0 {
		return new(big.Rat), neg, nil
	}
	e := -16382
	if exp != 0 {
		e = int(exp) - 16383
	}
	shift := e - int(p) + 1
	if neg {
		sig.Neg(sig)
	}
	v := new(big.Rat).SetInt(sig)
	if shift >= 0 {
		v.Mul(v, new(big.Rat).SetInt(new(big.Int).Lsh(big.NewInt(1), uint(shift))))
	} else {
		v.Quo(v, new(big.Rat).SetInt(new(big.Int).Lsh(big.NewInt(1), uint(-shift))))
	}
	return v, false, nil
}

func ParseLongDoubleLiteral(t PpToken, target Target, modes ...FenvRounding) ([2]uint64, error) {
	var zero [2]uint64
	number, suffix, err := splitFloatLiteral(t)
	if err != nil {
		return zero, err
	}
	if suffix != "l" && suffix != "L" {
		return zero, t.Pos.Errorf("invalid long double constant: %q", t.Text)
	}
	if _, err = targetLongDoublePrecision(target); err != nil {
		return zero, err
	}
	value, err := parseFloatRational(number)
	if err != nil {
		return zero, t.Pos.Errorf("invalid or out of range floating constant: %q", t.Text)
	}

	bits, err := EncodeLongDouble(value, false, target.LongDouble, modes...)
	if err != nil {
		return zero, t.Pos.Errorf("floating constant is out of range: %q", t.Text)
	}
	return bits, nil
}

// roundingMode maps the dynamic/default mode to the implementation default.
func roundingMode(modes []FenvRounding) FenvRounding {
	if len(modes) == 0 || modes[0] == FenvDynamic {
		return fenvNearest
	}
	return modes[0]
}

func roundIncrement(mode FenvRounding, negative, inexact bool, halfCmp int, odd bool) bool {
	if !inexact {
		return false
	}
	switch mode {
	case FenvDown:
		return negative
	case FenvUp:
		return !negative
	case FenvTowardZero:
		return false
	default:
		return halfCmp > 0 || halfCmp == 0 && odd
	}
}

// encodeFloat rounds directly to the destination format, including subnormals,
// avoiding a second rounding through the host float64 format.
func encodeFloat(value *big.Rat, negativeZero bool, typ CType, mode FenvRounding) (uint64, error) {
	p, bias, maxExp := 53, 1023, 1023
	if typ.Width == 32 {
		p, bias, maxExp = 24, 127, 127
	}
	negative := value.Sign() < 0 || value.Sign() == 0 && negativeZero
	var sign uint64
	if negative {
		sign = uint64(1) << uint(typ.Width-1)
	}
	if value.Sign() == 0 {
		return sign, nil
	}
	n := new(big.Int).Abs(value.Num())
	d := value.Denom()
	e := n.BitLen() - d.BitLen()
	if e >= 0 {
		if n.Cmp(new(big.Int).Lsh(new(big.Int).Set(d), uint(e))) < 0 {
			e--
		}
	} else if new(big.Int).Lsh(new(big.Int).Set(n), uint(-e)).Cmp(d) < 0 {
		e--
	}
	if e > maxExp {
		if overflowFinite(mode, negative) {
			return sign | (uint64(2*bias) << uint(p-1)) | (uint64(1)<<uint(p-1) - 1), nil
		}
		// Annex F.2.2: infinities are representable, so every real number is in range.
		return sign | uint64(2*bias+1)<<uint(p-1), nil
	}
	minExp := 1 - bias
	shift := p - 1 - e
	if e < minExp {
		shift = p - 1 - minExp
	}
	num, den := new(big.Int).Set(n), new(big.Int).Set(d)
	if shift >= 0 {
		num.Lsh(num, uint(shift))
	} else {
		den.Lsh(den, uint(-shift))
	}
	q, r := new(big.Int), new(big.Int)
	q.QuoRem(num, den, r)
	cmp := new(big.Int).Lsh(new(big.Int).Set(r), 1).Cmp(den)
	if roundIncrement(mode, negative, r.Sign() != 0, cmp, q.Bit(0) != 0) {
		q.Add(q, big.NewInt(1))
	}
	if e < minExp {
		e = minExp
		if q.BitLen() < p {
			e = minExp - 1
		}
	} else if q.BitLen() > p {
		q.Rsh(q, 1)
		e++
	}
	if e > maxExp {
		if overflowFinite(mode, negative) {
			return sign | (uint64(2*bias) << uint(p-1)) | (uint64(1)<<uint(p-1) - 1), nil
		}
		// Annex F.2.2: infinities are representable, so every real number is in range.
		return sign | uint64(2*bias+1)<<uint(p-1), nil
	}
	exp := uint64(0)
	if e >= minExp {
		exp = uint64(e + bias)
		q.SetBit(q, p-1, 0)
	}
	return sign | exp<<uint(p-1) | q.Uint64(), nil
}

// parseFloatRational bounds the work required by very large literal exponents.
// The sentinel for tiny nonzero values is below every supported format's
// subnormal range, but retains its sign and nonzero status for directed rounding.
func parseFloatRational(number string) (*big.Rat, error) {
	if len(number) > 100000 {
		return nil, fmt.Errorf("floating constant is too long")
	}
	marker := strings.IndexAny(number, "eE")
	if strings.HasPrefix(number, "0x") || strings.HasPrefix(number, "0X") {
		marker = strings.IndexAny(number, "pP")
	}
	if marker >= 0 {
		exponent, err := strconv.ParseInt(number[marker+1:], 10, 32)
		if err != nil || exponent > 500000 || exponent < -500000 {
			nonzero := false
			for _, c := range number[:marker] {
				if c >= '1' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' {
					nonzero = true
				}
			}
			if !nonzero {
				return new(big.Rat), nil
			}
			if strings.HasPrefix(number[marker+1:], "-") {
				return new(big.Rat).SetFrac(big.NewInt(1), new(big.Int).Lsh(big.NewInt(1), 1000000)), nil
			}
			// Larger than every supported format's range: converts to infinity.
			return new(big.Rat).SetInt(new(big.Int).Lsh(big.NewInt(1), 1000000)), nil
		}
	}
	value, ok := new(big.Rat).SetString(number)
	if !ok {
		return nil, fmt.Errorf("invalid floating constant")
	}
	return value, nil
}

func overflowFinite(mode FenvRounding, negative bool) bool {
	return mode == FenvTowardZero || mode == FenvDown && !negative || mode == FenvUp && negative
}

// longDoubleInfinity returns the infinity whose sign is already set in out
// (Annex F.2.2: every real number is in range, so overflow yields infinity).
func longDoubleInfinity(out [2]uint64, format LongDoubleFormat) [2]uint64 {
	if format == LongDoubleX87 {
		out[0] = 1 << 63
		out[1] |= 0x7fff
	} else {
		out[0] = 0
		out[1] |= 0x7fff << 48
	}
	return out
}
