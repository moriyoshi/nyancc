package frontend

import (
	"math/big"
	"testing"
)

func TestLongDoubleCodec(t *testing.T) {
	for _, tc := range []struct {
		arch, lit string
		bits      [2]uint64
	}{
		{"amd64", "1.0L", [2]uint64{0x8000000000000000, 0x3fff}},
		{"arm64", "1.0L", [2]uint64{0, 0x3fff000000000000}},
		{"amd64", "0x1p-16445L", [2]uint64{1, 0}},
		{"arm64", "0x1p-16494L", [2]uint64{1, 0}},
		{"amd64", "0x1p-16446L", [2]uint64{}},
		{"arm64", "0x1p-16495L", [2]uint64{}},
		{"amd64", "0x1.0000000000000001p0L", [2]uint64{0x8000000000000000, 0x3fff}},
		{"amd64", "0x1.0000000000000003p0L", [2]uint64{0x8000000000000002, 0x3fff}},
		{"arm64", "0x1.00000000000000000000000000008p0L", [2]uint64{0, 0x3fff000000000000}},
	} {
		t.Run(tc.arch+tc.lit, func(t *testing.T) {
			got, err := ParseLongDoubleLiteral(PpToken{Kind: PpNumber, Text: tc.lit}, TargetFor(tc.arch))
			if err != nil || got != tc.bits {
				t.Fatalf("got %#v, %v; want %#v", got, err, tc.bits)
			}
			v, neg, err := DecodeLongDouble(got, TargetFor(tc.arch).LongDouble)
			if err != nil {
				t.Fatal(err)
			}
			again, err := EncodeLongDouble(v, neg, TargetFor(tc.arch).LongDouble)
			if err != nil || again != got {
				t.Fatalf("round trip %#v %v", again, err)
			}
		})
	}
	for _, arch := range []string{"amd64", "arm64"} {
		b, err := EncodeLongDouble(new(big.Rat), true, TargetFor(arch).LongDouble)
		if err != nil {
			t.Fatal(err)
		}
		v, neg, err := DecodeLongDouble(b, TargetFor(arch).LongDouble)
		if err != nil || v.Sign() != 0 || !neg {
			t.Fatalf("negative zero %s: %v %v %v", arch, v, neg, err)
		}
	}
}

func TestLongDoubleLiteralRejections(t *testing.T) {
	for _, lit := range []string{"1.0", "0x1.0L", "1e+L", "1.0df"} {
		if _, err := ParseLongDoubleLiteral(PpToken{Kind: PpNumber, Text: lit}, TargetFor("amd64")); err == nil {
			t.Errorf("accepted %q", lit)
		}
	}
	for _, lit := range []string{"0e999999999999999999L", "1e-999999999999999999L"} {
		if b, err := ParseLongDoubleLiteral(PpToken{Kind: PpNumber, Text: lit}, TargetFor("amd64")); err != nil || b != [2]uint64{} {
			t.Errorf("%q: %v %v", lit, b, err)
		}
	}
}
