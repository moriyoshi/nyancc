package frontend

import "testing"

func TestAtomicLvalueConversion(t *testing.T) {
	typ, err := qualifyCType(TargetIntType, CAtomic|CVolatile)
	if err != nil {
		t.Fatal(err)
	}
	lvalue := &IntExpression{Op: "local", Typ: typ}
	value := DecayCValue(lvalue)
	if value.Op != "atomic_read" || value.Left != lvalue || value.Typ != TargetIntType || !lvalue.Typ.IsAtomic() {
		t.Fatalf("atomic lvalue conversion lost type or operand: %#v", value)
	}
}
