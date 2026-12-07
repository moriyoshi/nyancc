package frontend

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// decodeCStringLiterals uses the target's UTF-8 execution encoding and UTF-16
// and UTF-32 encodings for the corresponding prefixed literals.
func decodeCStringLiterals(tokens []PpToken, target Target) (elem CType, units []uint64, err error) {
	if len(tokens) == 0 {
		return CType{}, nil, SourcePosition{}.Errorf("expected string literal")
	}
	prefix := ""
	for _, token := range tokens {
		q := strings.IndexByte(token.Text, '"')
		if token.Kind != ppString || q < 0 || len(token.Text) < q+2 || token.Text[len(token.Text)-1] != '"' {
			return CType{}, nil, token.Pos.Errorf("invalid string literal: %q", token.Text)
		}
		p := token.Text[:q]
		switch p {
		case "", "u8", "u", "U", "L":
		default:
			return CType{}, nil, token.Pos.Errorf("invalid string literal prefix: %q", p)
		}
		if p != "" {
			if prefix != "" && prefix != p {
				return CType{}, nil, token.Pos.Errorf("incompatible string literal prefixes %q and %q", prefix, p)
			}
			prefix = p
		}
	}
	max := uint64(255)
	switch prefix {
	case "":
		elem = TargetPlainChar(target)
	case "u8":
		elem = targetUChar
	case "u":
		elem, max = TargetUShort, 0xffff
	case "U":
		elem, max = TargetUInt, 0xffffffff
	case "L":
		elem, max = targetWideChar(target), 0xffffffff
	}
	for _, token := range tokens {
		bad := func(reason string) (CType, []uint64, error) {
			return CType{}, nil, token.Pos.Errorf("%s: %q", reason, token.Text)
		}
		q := strings.IndexByte(token.Text, '"')
		content := token.Text[q+1 : len(token.Text)-1]
		for i := 0; i < len(content); {
			var v uint64
			numeric := false
			if content[i] != '\\' {
				r, size := utf8.DecodeRuneInString(content[i:])
				if r == utf8.RuneError && size == 1 || r == '"' || r == '\n' || r == '\r' {
					return bad("invalid character in string literal")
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
					return bad("string escape out of range")
				}
				units = append(units, v)
			} else if prefix == "" || prefix == "u8" {
				var buf [utf8.UTFMax]byte
				n := utf8.EncodeRune(buf[:], rune(v))
				for _, b := range buf[:n] {
					units = append(units, uint64(b))
				}
			} else if prefix == "u" && v > 0xffff {
				hi, lo := utf16.EncodeRune(rune(v))
				units = append(units, uint64(hi), uint64(lo))
			} else {
				units = append(units, v)
			}
		}
	}
	return elem, append(units, 0), nil
}
