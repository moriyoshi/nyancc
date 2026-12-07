package frontend

import (
	"strings"
	"unicode/utf8"
)

// parseCharacterConstant uses an ASCII-compatible UTF-8 execution encoding,
// 16-bit char16_t, and 32-bit char32_t and wchar_t. Ordinary multicharacter
// constants pack up to four UTF-8 bytes into an int, most significant first.
// A wide multicharacter constant has the value of its last wide character.
func parseCharacterConstant(t PpToken, target Target) (uint64, TargetInt, error) {
	bad := func(reason string) (uint64, TargetInt, error) {
		return 0, TargetInt{}, t.Pos.Errorf("%s: %q", reason, t.Text)
	}
	if t.Kind != ppCharacter {
		return bad("invalid character constant")
	}
	s := t.Text
	q := strings.IndexByte(s, '\'')
	if q < 0 || len(s) < q+3 || s[len(s)-1] != '\'' {
		return bad("invalid character constant")
	}
	prefix := s[:q]
	typ, max := TargetIntType, uint64(255)
	switch prefix {
	case "":
	case "u8":
		typ = targetUChar
	case "u":
		typ, max = TargetUShort, 0xffff
	case "U":
		typ, max = TargetUInt, 0xffffffff
	case "L":
		typ, max = targetWideChar(target), 0xffffffff
	default:
		return bad("invalid character constant prefix")
	}
	content := s[q+1 : len(s)-1]
	units := make([]uint64, 0, 4)
	for i := 0; i < len(content); {
		var v uint64
		numeric := false
		if content[i] != '\\' {
			r, size := utf8.DecodeRuneInString(content[i:])
			if r == utf8.RuneError && size == 1 || r == '\'' || r == '\n' || r == '\r' {
				return bad("invalid character in character constant")
			}
			v, i = uint64(r), i+size
		} else {
			i++
			if i == len(content) {
				return bad("incomplete escape sequence")
			}
			c := content[i]
			i++
			switch c {
			case '\'', '"', '?', '\\':
				v = uint64(c)
			case 'a':
				v = 7
			case 'b':
				v = 8
			case 'f':
				v = 12
			case 'n':
				v = 10
			case 'r':
				v = 13
			case 't':
				v = 9
			case 'v':
				v = 11
			case 'x', 'o', 'u', 'U':
				base, count, delimited := uint64(16), 0, false
				if c == 'o' {
					base = 8
				}
				if i < len(content) && content[i] == '{' && c != 'U' {
					delimited = true
					i++
				} else if c == 'o' {
					return bad("invalid octal escape sequence")
				} else if c == 'u' {
					count = 4
				} else if c == 'U' {
					count = 8
				}
				start := i
				for i < len(content) && (count == 0 || i-start < count) {
					ch := content[i]
					var d uint64
					switch {
					case ch >= '0' && ch <= '9':
						d = uint64(ch - '0')
					case ch >= 'a' && ch <= 'f':
						d = uint64(ch - 'a' + 10)
					case ch >= 'A' && ch <= 'F':
						d = uint64(ch - 'A' + 10)
					default:
						d = 16
					}
					if d >= base {
						break
					}
					if v > (0xffffffff-d)/base {
						return bad("escape sequence out of range")
					}
					v = v*base + d
					i++
				}
				if i == start || count != 0 && i-start != count {
					return bad("invalid escape sequence")
				}
				if delimited {
					if i == len(content) || content[i] != '}' {
						return bad("invalid delimited escape sequence")
					}
					i++
				}
				numeric = c == 'x' || c == 'o'
				if !numeric && (v > 0x10ffff || v >= 0xd800 && v <= 0xdfff) {
					return bad("invalid universal character name")
				}
			default:
				if c < '0' || c > '7' {
					return bad("unknown escape sequence")
				}
				numeric = true
				v = uint64(c - '0')
				for j := 1; j < 3 && i < len(content) && content[i] >= '0' && content[i] <= '7'; j++ {
					v = v*8 + uint64(content[i]-'0')
					i++
				}
			}
		}
		if numeric {
			if v > max {
				return bad("character escape out of range")
			}
			units = append(units, v)
		} else if prefix == "" || prefix == "u8" {
			var buf [utf8.UTFMax]byte
			n := utf8.EncodeRune(buf[:], rune(v))
			for _, b := range buf[:n] {
				units = append(units, uint64(b))
			}
		} else {
			if v > max || prefix == "u" && v > 0xffff {
				return bad("character requires multiple code units")
			}
			units = append(units, v)
		}
	}
	if len(units) == 0 || prefix != "" && prefix != "L" && len(units) != 1 {
		return bad("invalid number of character code units")
	}
	var value uint64
	if prefix == "L" {
		value = units[len(units)-1]
	} else {
		// A multicharacter constant has an implementation-defined value
		// (6.4.4.5p11, not a constraint); like gcc, keep the last four.
		for _, u := range units {
			value = (value<<8 | u) & 0xffffffff
		}
	}
	if prefix == "" && len(units) == 1 && !TargetPlainChar(target).Unsigned && value >= 128 {
		value |= ^uint64(255)
	}
	if (prefix == "" && len(units) >= 4 || prefix == "L" && !typ.Unsigned) && value >= 1<<31 {
		value |= ^uint64(0xffffffff)
	}
	return value, typ, nil
}
