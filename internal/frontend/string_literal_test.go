package frontend

import (
	"reflect"
	"testing"
)

func TestDecodeCStringLiterals(t *testing.T) {
	tests := []struct {
		texts []string
		typ   CType
		units []uint64
	}{
		{[]string{`""`}, targetChar, []uint64{0}},
		{[]string{`"a\0b"`}, targetChar, []uint64{'a', 0, 'b', 0}},
		{[]string{`"\x41"`, `"f"`}, targetChar, []uint64{'A', 'f', 0}},
		{[]string{`"\o{101}\x{42}\u{43}\n"`}, targetChar, []uint64{'A', 'B', 'C', 10, 0}},
		{[]string{`"α"`, `u8"😀"`}, targetUChar, []uint64{0xce, 0xb1, 0xf0, 0x9f, 0x98, 0x80, 0}},
		{[]string{`u"😀"`, `"\x41"`}, TargetUShort, []uint64{0xd83d, 0xde00, 'A', 0}},
		{[]string{`u"\xd83d\xde00"`}, TargetUShort, []uint64{0xd83d, 0xde00, 0}},
		{[]string{`U"\U0001f600"`}, TargetUInt, []uint64{0x1f600, 0}},
		{[]string{`L"α"`}, TargetIntType, []uint64{0x3b1, 0}},
	}
	for _, tt := range tests {
		t.Run(tt.texts[0], func(t *testing.T) {
			tokens := make([]PpToken, len(tt.texts))
			for i, text := range tt.texts {
				tokens[i] = PpToken{Kind: ppString, Text: text}
			}
			typ, units, err := decodeCStringLiterals(tokens, TargetFor("amd64"))
			if err != nil || typ != tt.typ || !reflect.DeepEqual(units, tt.units) {
				t.Fatalf("got %v, %v, %v; want %v, %v", typ, units, err, tt.typ, tt.units)
			}
		})
	}
}

func TestDecodeCStringLiteralErrors(t *testing.T) {
	for _, texts := range [][]string{
		nil, {`u"a"`, `U"b"`}, {`u8""`, `L""`}, {`x""`}, {`"\x"`},
		{`"\x100"`}, {`u"\x10000"`}, {`"\uD800"`}, {`"\U00110000"`},
		{`"\u12"`}, {`"\o{}"`}, {`"\z"`}, {`"unterminated`},
	} {
		tokens := make([]PpToken, len(texts))
		for i, text := range texts {
			tokens[i] = PpToken{Kind: ppString, Text: text}
		}
		if _, _, err := decodeCStringLiterals(tokens, TargetFor("amd64")); err == nil {
			t.Fatalf("unexpected success: %q", texts)
		}
	}
	if _, _, err := decodeCStringLiterals([]PpToken{{Kind: ppCharacter, Text: `"a"`}}, TargetFor("amd64")); err == nil {
		t.Fatal("accepted non-string token")
	}
}
