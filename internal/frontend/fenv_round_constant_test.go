package frontend

import (
	"math"
	"math/big"
	"testing"
)

func TestDirectedConstantRounding(t *testing.T) {
	half := new(big.Rat).SetFrac(big.NewInt(1<<24+1), big.NewInt(1<<24))
	for _, tc := range []struct {
		mode               FenvRounding
		positive, negative uint64
	}{
		{fenvNearest, 0x3f800000, 0xbf800000},
		{FenvDown, 0x3f800000, 0xbf800001},
		{FenvUp, 0x3f800001, 0xbf800000},
		{FenvTowardZero, 0x3f800000, 0xbf800000},
	} {
		for _, neg := range []bool{false, true} {
			v := new(big.Rat).Set(half)
			want := tc.positive
			if neg {
				v.Neg(v)
				want = tc.negative
			}
			got, err := encodeFloat(v, false, TargetFloat, tc.mode)
			if err != nil || got != want {
				t.Errorf("mode %v negative %v: got %#x, %v; want %#x", tc.mode, neg, got, err, want)
			}
		}
	}
	tiny := new(big.Rat).SetFrac(big.NewInt(1), new(big.Int).Lsh(big.NewInt(1), 200))
	got, err := encodeFloat(tiny, false, TargetFloat, FenvUp)
	if err != nil || got != 1 {
		t.Fatalf("upward tiny: %#x, %v", got, err)
	}
	left := &IntExpression{Op: "float", Typ: TargetDouble, Literal: math.Float64bits(1)}
	right := &IntExpression{Op: "float", Typ: TargetDouble, Literal: math.Float64bits(-1)}
	expr := &IntExpression{Op: "+", Typ: TargetDouble, Left: left, Right: right, fenvRound: FenvDown}
	got, err = foldArithmeticConstant(expr)
	if err != nil || got != 1<<63 {
		t.Fatalf("downward cancellation: %#x, %v", got, err)
	}
}
