package frontend

import "math/bits"

// ParseIntLiteral implements the ordinary integer constant types from
// N3220 6.4.4.2 on the LP64 target.
func ParseIntLiteral(t PpToken) (uint64, TargetInt, error) {
	return parseIntLiteral(t, TargetFor(""))
}

// parseIntLiteral types an integer constant by the rules of 6.4.4.1 for the
// integer model of target.
func parseIntLiteral(t PpToken, target Target) (uint64, TargetInt, error) {
	bad := func(reason string) (uint64, TargetInt, error) {
		return 0, TargetInt{}, t.Pos.Errorf("%s: %q", reason, t.Text)
	}
	s := t.Text
	if t.Kind != PpNumber || len(s) == 0 || s[0] < '0' || s[0] > '9' {
		return bad("invalid integer constant")
	}
	base, start := uint64(10), 0
	if s[0] == '0' {
		base = 8
		if len(s) >= 2 && (s[1] == 'x' || s[1] == 'X') {
			base, start = 16, 2
		} else if len(s) >= 2 && (s[1] == 'b' || s[1] == 'B') {
			base, start = 2, 2
		}
	}
	digit := func(c byte) (uint64, bool) {
		var d byte
		switch {
		case c >= '0' && c <= '9':
			d = c - '0'
		case c >= 'a' && c <= 'f':
			d = c - 'a' + 10
		case c >= 'A' && c <= 'F':
			d = c - 'A' + 10
		default:
			return 0, false
		}
		return uint64(d), uint64(d) < base
	}
	var value uint64
	overflow := false
	i := start
	digits := 0
	for i < len(s) {
		if s[i] == '\'' {
			if digits == 0 || i+1 == len(s) {
				return bad("invalid digit separator in integer constant")
			}
			if _, ok := digit(s[i+1]); !ok {
				return bad("invalid digit separator in integer constant")
			}
			i++
		}
		d, ok := digit(s[i])
		if !ok {
			break
		}
		if value > (^uint64(0)-d)/base {
			overflow = true
		} else if !overflow {
			value = value*base + d
		}
		digits++
		i++
	}
	if digits == 0 {
		return bad("invalid integer constant")
	}
	suffix := s[i:]
	unsigned, length, bitPrecise := false, 0, false
	switch suffix {
	case "":
	case "u", "U":
		unsigned = true
	case "l", "L":
		length = 1
	case "ll", "LL":
		length = 2
	case "ul", "uL", "Ul", "UL", "lu", "lU", "Lu", "LU":
		unsigned, length = true, 1
	case "ull", "uLL", "Ull", "ULL", "llu", "llU", "LLu", "LLU":
		unsigned, length = true, 2
	case "wb", "WB":
		bitPrecise = true
	case "uwb", "uWB", "Uwb", "UWB", "wbu", "wbU", "WBu", "WBU":
		unsigned, bitPrecise = true, true
	default:
		return bad("invalid integer constant")
	}
	if overflow {
		return bad("integer constant is out of range")
	}
	if bitPrecise {
		width := bits.Len64(value)
		if !unsigned {
			width++ // Account for the sign bit.
			if width < 2 {
				width = 2
			}
		} else if width == 0 {
			width = 1
		}
		if width > BitIntMaxWidth {
			return bad("integer constant is out of range")
		}
		return value, bitIntType(width, unsigned), nil
	}
	long, uLong, longLong, uLongLong := target.Long(), target.ULong(), target.LongLong(), target.ULongLong()
	uInt := TargetUInt
	var candidates []TargetInt
	switch {
	case unsigned && length == 2:
		candidates = []TargetInt{uLongLong}
	case unsigned && length == 1:
		candidates = []TargetInt{uLong, uLongLong}
	case unsigned:
		candidates = []TargetInt{uInt, uLong, uLongLong}
	case length == 2 && base == 10:
		candidates = []TargetInt{longLong}
	case length == 2:
		candidates = []TargetInt{longLong, uLongLong}
	case length == 1 && base == 10:
		candidates = []TargetInt{long, longLong}
	case length == 1:
		candidates = []TargetInt{long, uLong, longLong, uLongLong}
	case base == 10:
		candidates = []TargetInt{TargetIntType, long, longLong}
	default:
		candidates = []TargetInt{TargetIntType, uInt, long, uLong, longLong, uLongLong}
	}
	for _, typ := range candidates {
		bits := typ.Width
		if !typ.Unsigned {
			bits--
		}
		if bits == 64 || value < uint64(1)<<bits {
			return value, typ, nil
		}
	}
	return bad("integer constant is out of range")
}
