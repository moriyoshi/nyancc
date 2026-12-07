package frontend

import (
	"encoding/binary"
	"math"
	"testing"
)

func TestComplexConstantAndStaticStorage(t *testing.T) {
	for _, component := range []CType{TargetFloat, TargetDouble, LongDoubleType(TargetFor("amd64")), LongDoubleType(TargetFor("arm64"))} {
		typ := ComplexType(component)
		lit := func(x float64) *IntExpression {
			return &IntExpression{Op: "float", Typ: TargetDouble, Literal: math.Float64bits(x)}
		}
		makeComplex := func(x, y float64) *IntExpression {
			return &IntExpression{Op: "complex", Typ: typ, Left: lit(x), Right: lit(y)}
		}
		a, b := makeComplex(1, 2), makeComplex(3, 4)
		product := &IntExpression{Op: "*", Typ: typ, Left: a, Right: b}
		value, err := foldComplexConstant(product, typ)
		if err != nil {
			t.Fatalf("%s: %v", component.Name, err)
		}
		real, _, err := wideRat(value.real)
		if err != nil || real.RatString() != "-5" {
			t.Fatalf("real: %v, %v", real, err)
		}
		imag, _, err := wideRat(value.imag)
		if err != nil || imag.RatString() != "10" {
			t.Fatalf("imaginary: %v, %v", imag, err)
		}
		image := NativeDataObject{}
		if err := initializeCValue(&image, 0, typ, product, nil, nil); err != nil {
			t.Fatal(err)
		}
		if len(image.Contents) != 2*component.Size() {
			t.Fatalf("storage size = %d", len(image.Contents))
		}
		for i, v := range []wideArithmeticValue{value.real, value.imag} {
			var bytes [16]byte
			binary.LittleEndian.PutUint64(bytes[:8], v.bits[0])
			binary.LittleEndian.PutUint64(bytes[8:], v.bits[1])
			for j := 0; j < component.Size(); j++ {
				if image.Contents[i*component.Size()+j] != bytes[j] {
					t.Fatalf("component %d byte %d", i, j)
				}
			}
		}
		eq := &IntExpression{Op: "==", Typ: TargetIntType, Left: a, Right: a}
		if got, err := EvaluateArithmeticConstant(eq); err != nil || got != 1 {
			t.Fatalf("equality = %d, %v", got, err)
		}
		conv := &IntExpression{Op: "cast", Typ: TargetBool, Left: makeComplex(0, 2)}
		if got, err := EvaluateArithmeticConstant(conv); err != nil || got != 1 {
			t.Fatalf("bool = %d, %v", got, err)
		}
	}
}

func TestComplexExtremeConstantArithmetic(t *testing.T) {
	typ := ComplexType(TargetDouble)
	lit := func(x float64) *IntExpression {
		return &IntExpression{Op: "float", Typ: TargetDouble, Literal: math.Float64bits(x)}
	}
	c := func(r, i float64) *IntExpression {
		return &IntExpression{Op: "complex", Typ: typ, Left: lit(r), Right: lit(i)}
	}
	cases := []struct {
		op   string
		a, b *IntExpression
		r, i float64
	}{
		{"/", c(1e300, 1e300), c(1e300, 1e300), 1, 0},
		{"/", c(1e-300, 1e-300), c(1e-300, 1e-300), 1, 0},
	}
	for _, tc := range cases {
		v, err := foldComplexConstant(&IntExpression{Op: tc.op, Typ: typ, Left: tc.a, Right: tc.b}, typ)
		if err != nil {
			t.Fatal(err)
		}
		if got := math.Float64frombits(v.real.bits[0]); got != tc.r {
			t.Fatalf("real = %g, want %g", got, tc.r)
		}
		if got := math.Float64frombits(v.imag.bits[0]); got != tc.i {
			t.Fatalf("imag = %g, want %g", got, tc.i)
		}
	}
	product := &IntExpression{Op: "*", Typ: typ, Left: c(1e200, 1e199), Right: c(1.8e108, 2e107)}
	v, err := foldComplexConstant(product, typ)
	if err != nil {
		t.Fatal(err)
	}
	r, i := math.Float64frombits(v.real.bits[0]), math.Float64frombits(v.imag.bits[0])
	if math.Abs(r/1.78e308-1) > 1e-15 || math.Abs(i/3.8e307-1) > 1e-15 {
		t.Fatalf("product = (%g, %g)", r, i)
	}

}
