package frontend

import (
	"math"
	"strings"
	"testing"
)

func TestFloatLiteral(t *testing.T) {
	tests := []struct {
		text string
		bits uint64
		typ  CType
	}{
		{"1.5", math.Float64bits(1.5), TargetDouble},
		{".5f", uint64(math.Float32bits(.5)), TargetFloat},
		{"1.e+2F", uint64(math.Float32bits(100)), TargetFloat},
		{"1'2.5'0e-1", math.Float64bits(1.25), TargetDouble},
		{"0x1.fp+2", math.Float64bits(7.75), TargetDouble},
		{"0X.A'Bp-2f", uint64(math.Float32bits(171.0 / 1024)), TargetFloat},
		{"0x1p-149f", 1, TargetFloat},
		{"0x1.000001p0f", uint64(math.Float32bits(1)), TargetFloat},
	}
	for _, tc := range tests {
		t.Run(tc.text, func(t *testing.T) {
			if !isFloatLiteralSpelling(tc.text) {
				t.Fatal("not classified as floating")
			}
			bits, typ, err := ParseFloatLiteral(PpToken{Kind: PpNumber, Text: tc.text})
			if err != nil || bits != tc.bits || typ != tc.typ {
				t.Fatalf("got bits %#x, type %v, error %v; want %#x, %v", bits, typ, err, tc.bits, tc.typ)
			}
		})
	}
}

func TestFloatLiteralInvalid(t *testing.T) {
	for _, s := range []string{"1", "1f", ".", "1e", "1e+", "0x1.0", "0x.p1", "0x1p", "1'.0", "1.'0", "1.0e'1", "1.0e1'", "1.0''0", "0x1p1'a", "1.0ff", "0x1p0df"} {
		t.Run(s, func(t *testing.T) {
			if _, _, err := ParseFloatLiteral(PpToken{Kind: PpNumber, Text: s, Pos: SourcePosition{Line: 3, column: 4}}); err == nil || !strings.Contains(err.Error(), "3:4:") {
				t.Fatalf("expected positioned error, got %v", err)
			}
		})
	}
	for _, s := range []string{"1.0L", "1.0df", "1e2DD", "1.0dl"} {
		if _, _, err := ParseFloatLiteral(PpToken{Kind: PpNumber, Text: s}); err == nil || !strings.Contains(err.Error(), "not supported") {
			t.Errorf("%s: expected unsupported diagnostic, got %v", s, err)
		}
	}
	if _, _, err := ParseFloatLiteral(PpToken{Kind: ppIdentifier, Text: "1.0"}); err == nil {
		t.Error("accepted non-number token")
	}
}

func TestFloatLiteralClassification(t *testing.T) {
	for _, s := range []string{"0x1e", "0x1f", "0xdeadbeef", "1", "1u", "0b101"} {
		if isFloatLiteralSpelling(s) {
			t.Errorf("integer spelling %q classified as floating", s)
		}
	}
	for _, s := range []string{"1.0", "1e3", ".1", "0x1p2", "0x1.0"} {
		if !isFloatLiteralSpelling(s) {
			t.Errorf("floating spelling %q classified as integer", s)
		}
	}
}
