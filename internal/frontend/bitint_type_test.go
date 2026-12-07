package frontend

import "testing"

func TestBitIntTypeRules(t *testing.T) {
	for _, tc := range []struct{ width, size int }{{1, 1}, {8, 1}, {9, 2}, {16, 2}, {17, 4}, {32, 4}, {33, 8}, {64, 8}} {
		typ := bitIntType(tc.width, true)
		if typ.Size() != tc.size || TargetPromote(typ) != typ {
			t.Fatalf("unsigned _BitInt(%d): size %d, promotion %v", tc.width, typ.Size(), TargetPromote(typ))
		}
	}
	signed32, unsigned32 := bitIntType(32, false), bitIntType(32, true)
	if CompatibleCType(signed32, TargetIntType) || !CompatibleCType(signed32, bitIntType(32, false)) {
		t.Fatal("bit-precise type compatibility is incorrect")
	}
	if got := TargetCommonInt(signed32, TargetUInt); got != TargetUInt {
		t.Fatalf("mixed standard and bit-precise rank: got %v", got)
	}
	if got := TargetCommonInt(unsigned32, TargetLong); got != TargetLong {
		t.Fatalf("wider signed type must represent unsigned operand: got %v", got)
	}
	if got := TargetCommonInt(bitIntType(63, false), TargetUInt); got != bitIntType(63, false) {
		t.Fatalf("higher-ranked bit-precise type: got %v", got)
	}
}
