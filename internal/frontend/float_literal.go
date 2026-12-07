package frontend

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

// isFloatLiteralSpelling distinguishes potential floating constants from
// integer constants, including malformed spellings which need a diagnostic.
func isFloatLiteralSpelling(s string) bool {
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		return strings.ContainsAny(s[2:], ".pP")
	}
	return strings.ContainsAny(s, ".eE")
}

// parseFloatLiteral parses the C floating-constant grammar before handing its
// numeric portion to strconv for correctly rounded IEEE conversion.
func splitFloatLiteral(t PpToken) (string, string, error) {
	bad := func(reason string) (string, string, error) {
		return "", "", t.Pos.Errorf("%s: %q", reason, t.Text)
	}
	if t.Kind != PpNumber {
		return bad("invalid floating constant")
	}
	s := t.Text
	i := 0
	hex := strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X")
	if hex {
		i = 2
	}
	digit := func(c byte, base16 bool) bool {
		return decimalDigit(c) || base16 && (c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F')
	}
	// A quote belongs to a digit sequence only when followed by a digit.
	// Otherwise it is left unconsumed and rejected with the suffix.
	digits := func(base16 bool) int {
		count := 0
		for i < len(s) && digit(s[i], base16) {
			i++
			count++
			if i+1 < len(s) && s[i] == '\'' && digit(s[i+1], base16) {
				i++
			}
		}
		return count
	}
	before := digits(hex)
	dot := i < len(s) && s[i] == '.'
	after := 0
	if dot {
		i++
		after = digits(hex)
	}
	if before+after == 0 {
		return bad("invalid floating constant")
	}
	exponent := i < len(s) && ((!hex && (s[i] == 'e' || s[i] == 'E')) || (hex && (s[i] == 'p' || s[i] == 'P')))
	if exponent {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		if digits(false) == 0 {
			return bad("invalid floating constant")
		}
	}
	if hex && !exponent || !hex && !dot && !exponent {
		return bad("invalid floating constant")
	}
	number := strings.ReplaceAll(s[:i], "'", "")
	switch s[i:] {
	case "", "f", "F", "l", "L":
		return number, s[i:], nil
	case "df", "DF", "dd", "DD", "dl", "DL":
		if hex {
			return bad("invalid floating constant")
		}
		return bad("decimal floating constants are not supported")
	default:
		return bad("invalid floating constant")
	}
}

func ParseFloatLiteral(t PpToken, modes ...FenvRounding) (uint64, CType, error) {
	bad := func(reason string) (uint64, CType, error) { return 0, CType{}, t.Pos.Errorf("%s: %q", reason, t.Text) }
	number, suffix, err := splitFloatLiteral(t)
	if err != nil {
		return 0, CType{}, err
	}
	typ, bitSize := TargetDouble, 64
	switch suffix {
	case "":
	case "f", "F":
		typ, bitSize = TargetFloat, 32
	case "l", "L":
		return bad("long double constants are not supported")
	default:
		return bad("invalid floating constant")
	}
	mode := roundingMode(modes)
	if mode != fenvNearest {
		value, err := parseFloatRational(number)
		if err != nil {
			return bad(err.Error())
		}
		bits, err := encodeFloat(value, false, typ, mode)
		if err != nil {
			return bad("floating constant is out of range")
		}
		return bits, typ, nil
	}
	value, err := strconv.ParseFloat(number, bitSize)
	if err != nil && !(errors.Is(err, strconv.ErrRange) && math.IsInf(value, 0)) {
		return bad("floating constant is out of range")
	}
	if bitSize == 32 {
		return uint64(math.Float32bits(float32(value))), typ, nil
	}
	return math.Float64bits(value), typ, nil
}
