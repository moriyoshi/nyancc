package frontend

import (
	"encoding/binary"
	"math"
	"testing"
)

func TestArithmeticFloatingConstants(t *testing.T) {
	f := func(v float32) *IntExpression {
		return &IntExpression{Op: "float", Typ: TargetFloat, Literal: uint64(math.Float32bits(v))}
	}
	d := func(v float64) *IntExpression {
		return &IntExpression{Op: "float", Typ: TargetDouble, Literal: math.Float64bits(v)}
	}
	i := func(v uint64) *IntExpression { return &IntExpression{Op: "literal", Typ: TargetIntType, Literal: v} }
	tests := []struct {
		name string
		expr *IntExpression
		want uint64
		fail bool
	}{
		{"round float operation", &IntExpression{Op: "+", Typ: TargetFloat, Left: f(16777216), Right: f(1)}, uint64(math.Float32bits(16777216)), false},
		{"mixed arithmetic", &IntExpression{Op: "+", Typ: TargetDouble, Left: d(1.5), Right: i(2)}, math.Float64bits(3.5), false},
		{"comparison", &IntExpression{Op: "<", Typ: TargetIntType, Left: f(1), Right: d(2)}, 1, false},
		{"negative zero", &IntExpression{Op: "-", Typ: TargetDouble, Left: d(0)}, math.Float64bits(math.Copysign(0, -1)), false},
		{"short circuit", &IntExpression{Op: "&&", Typ: TargetIntType, Left: d(0), Right: &IntExpression{Op: "/", Typ: TargetDouble, Left: d(1), Right: d(0)}}, 0, false},
		// F.8.5: translation-time division by zero yields an infinity.
		{"division by zero", &IntExpression{Op: "/", Typ: TargetDouble, Left: d(1), Right: d(0)}, math.Float64bits(math.Inf(1)), false},
		{"overflow", &IntExpression{Op: "*", Typ: TargetFloat, Left: f(math.MaxFloat32), Right: f(2)}, uint64(math.Float32bits(float32(math.Inf(1)))), false}, // F.2.2: overflow yields infinity
		{"float to int", &IntExpression{Op: "cast", Typ: TargetIntType, Left: d(-2.9)}, uint64(uint32(0xfffffffe)), false},
		{"float to int overflow", &IntExpression{Op: "cast", Typ: TargetIntType, Left: d(2147483648)}, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := EvaluateArithmeticConstant(tt.expr)
			if (err != nil) != tt.fail || (!tt.fail && got != tt.want) {
				t.Fatalf("got %#x, %v; want %#x, fail=%v", got, err, tt.want, tt.fail)
			}
		})
	}
}

func TestFloatingIntegerConstantRestrictions(t *testing.T) {
	literal := &IntExpression{Op: "float", Typ: TargetDouble, Literal: math.Float64bits(3.5)}
	cast := &IntExpression{Op: "cast", Typ: TargetIntType, Left: literal}
	if got, err := EvaluateIntConstant(cast); err != nil || got != 3 {
		t.Fatalf("immediate cast: %d, %v", got, err)
	}
	cast.Left = &IntExpression{Op: "+", Typ: TargetDouble, Left: literal}
	if _, err := EvaluateIntConstant(cast); err == nil {
		t.Fatal("accepted non-immediate floating operand")
	}
}

func TestFloatingStaticInitializers(t *testing.T) {
	tests := []struct {
		typ  CType
		expr *IntExpression
		want uint64
	}{
		{TargetFloat, &IntExpression{Op: "float", Typ: TargetDouble, Literal: math.Float64bits(math.Copysign(0, -1))}, uint64(math.Float32bits(float32(math.Copysign(0, -1))))},
		{TargetDouble, &IntExpression{Op: "literal", Typ: TargetIntType, Literal: 3}, math.Float64bits(3)},
		{TargetIntType, &IntExpression{Op: "float", Typ: TargetDouble, Literal: math.Float64bits(3.9)}, 3},
	}
	for _, tt := range tests {
		image := NativeDataObject{}
		if err := initializeCValue(&image, 0, tt.typ, tt.expr, nil, nil); err != nil {
			t.Fatal(err)
		}
		var word [8]byte
		copy(word[:], image.Contents)
		if got := binary.LittleEndian.Uint64(word[:]); got != tt.want {
			t.Errorf("%s: got %#x, want %#x", tt.typ.Name, got, tt.want)
		}
	}
}
