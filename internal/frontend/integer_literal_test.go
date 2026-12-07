package frontend

import (
	"strings"
	"testing"
)

func TestParseIntLiteral(t *testing.T) {
	cases := []struct {
		text  string
		value uint64
		typ   TargetInt
	}{
		{"0", 0, TargetIntType},
		{"0'7", 7, TargetIntType},
		{"0b11'01", 13, TargetIntType},
		{"0XFF'ff", 65535, TargetIntType},
		{"2147483647", 2147483647, TargetIntType},
		{"2147483648", 2147483648, TargetLong},
		{"0x80000000", 2147483648, TargetUInt},
		{"0xffffffff", 4294967295, TargetUInt},
		{"0x100000000", 4294967296, TargetLong},
		{"0xffffffffffffffff", ^uint64(0), TargetULong},
		{"18446744073709551615U", ^uint64(0), TargetULong},
		{"0xffffffffffffffffLL", ^uint64(0), targetULongLong},
		{"1lU", 1, TargetULong},
		{"1Ull", 1, targetULongLong},
		{"1LLu", 1, targetULongLong},
	}
	for _, tc := range cases {
		t.Run(tc.text, func(t *testing.T) {
			v, typ, err := ParseIntLiteral(PpToken{Kind: PpNumber, Text: tc.text})
			if err != nil || v != tc.value || typ != tc.typ {
				t.Fatalf("got (%d, %v, %v), want (%d, %v)", v, typ, err, tc.value, tc.typ)
			}
		})
	}
}

func TestParseIntLiteralInvalid(t *testing.T) {
	for _, s := range []string{
		"", ".5", "09", "0b", "0b2", "0x", "0x'1", "1''2",
		"1'", "1'u", "1.0", "1e+2", "1lL", "1uul", "123xyz",
		"18446744073709551616u", "9223372036854775808",
		"0x10000000000000000", "0xffffffffffffffffLLL",
		"1wB", "1Wb", "1uwB", "1wbL", "1wbuU",
		"9223372036854775808wb", "18446744073709551616uwb",
	} {
		t.Run(s, func(t *testing.T) {
			_, _, err := ParseIntLiteral(PpToken{Kind: PpNumber, Text: s, Pos: SourcePosition{Line: 3, column: 4}})
			if err == nil || !strings.Contains(err.Error(), "3:4:") {
				t.Fatalf("expected positioned error, got %v", err)
			}
		})
	}
	_, _, err := ParseIntLiteral(PpToken{Kind: ppIdentifier, Text: "1"})
	if err == nil {
		t.Fatal("expected non-number token to fail")
	}
}

func TestBitPreciseIntLiterals(t *testing.T) {
	cases := []struct {
		text     string
		value    uint64
		width    int
		unsigned bool
	}{
		{"0wb", 0, 2, false}, {"0uwb", 0, 1, true},
		{"1WB", 1, 2, false}, {"1wbu", 1, 1, true},
		{"0b11wb", 3, 3, false}, {"03UWB", 3, 2, true},
		{"0xFFwbU", 255, 8, true}, {"128uWB", 128, 8, true},
		{"9223372036854775807wb", 9223372036854775807, 64, false},
		{"18446744073709551615WBu", ^uint64(0), 64, true},
	}
	for _, tc := range cases {
		t.Run(tc.text, func(t *testing.T) {
			value, typ, err := ParseIntLiteral(PpToken{Kind: PpNumber, Text: tc.text})
			if err != nil || value != tc.value || typ != bitIntType(tc.width, tc.unsigned) {
				t.Fatalf("got (%d, %v, %v), want (%d, width %d, unsigned %v)", value, typ, err, tc.value, tc.width, tc.unsigned)
			}
		})
	}
}
