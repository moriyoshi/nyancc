package frontend

import "testing"

func TestLongDoubleConstantFolding(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		typ := LongDoubleType(TargetFor(arch))
		lit := func(s string) *IntExpression {
			b, err := ParseLongDoubleLiteral(PpToken{Kind: PpNumber, Text: s}, TargetFor(arch))
			if err != nil {
				t.Fatal(err)
			}
			return &IntExpression{Op: "long_double", Typ: typ, LongDouble: b}
		}
		one := lit("1.0L")
		tiny := lit("0x1p-60L")
		sum := &IntExpression{Op: "+", Typ: typ, Left: one, Right: tiny}
		bits, err := FoldLongDoubleConstant(sum, typ)
		if err != nil {
			t.Fatal(err)
		}
		if bits == one.LongDouble {
			t.Fatalf("%s lost long double precision", arch)
		}
		cmp := &IntExpression{Op: ">", Typ: TargetIntType, Left: sum, Right: one}
		v, err := EvaluateArithmeticConstant(cmp)
		if err != nil || v != 1 {
			t.Fatalf("%s comparison: %d %v", arch, v, err)
		}
		cast := &IntExpression{Op: "cast", Typ: TargetIntType, Left: lit("3.75L")}
		v, err = EvaluateIntConstant(cast)
		if err != nil || v != 3 {
			t.Fatalf("%s integer cast: %d %v", arch, v, err)
		}
		negative := &IntExpression{Op: "-", Typ: typ, Left: lit("0.0L")}
		bits, err = FoldLongDoubleConstant(negative, typ)
		if err != nil {
			t.Fatal(err)
		}
		_, neg, err := DecodeLongDouble(bits, TargetFor(arch).LongDouble)
		if err != nil || !neg {
			t.Fatalf("%s negative zero: %v %v", arch, neg, err)
		}
		div := &IntExpression{Op: "/", Typ: typ, Left: one, Right: lit("0.0L")}
		// F.8.5: translation-time division by zero is not diagnosed.
		if _, err := FoldLongDoubleConstant(div, typ); err != nil {
			t.Fatalf("division by zero: %v", err)
		}
	}
}
