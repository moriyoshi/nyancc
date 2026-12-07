package frontend

import "testing"

func TestTypeQualifierOperations(t *testing.T) {
	qualified := func(typ CType, q CQualifier) CType {
		t.Helper()
		out, err := qualifyCType(typ, q)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	ci := qualified(TargetIntType, CConst)
	if CompatibleCType(ci, TargetIntType) || CompatibleCType(PointerTo(ci), PointerTo(TargetIntType)) {
		t.Fatal("const must affect compatibility at each level")
	}
	if TargetPromote(qualified(TargetLong, CConst)) != TargetLong || CommonArithmeticType(qualified(TargetDouble, CConst), TargetIntType) != TargetDouble || !qualified(TargetBool, CConst).IsBool() {
		t.Fatal("arithmetic conversions must remove qualifiers")
	}
	if _, err := qualifyCType(TargetIntType, CRestrict); err == nil {
		t.Fatal("restrict int accepted")
	}
	if _, err := qualifyCType(PointerTo(FunctionType(TargetVoid, nil, false)), CRestrict); err == nil {
		t.Fatal("restrict function pointer accepted")
	}
	qualified(PointerTo(TargetVoid), CRestrict)
	arr, _ := ArrayOf(PointerTo(ci), 2)
	arr, _ = ArrayOf(arr, 3)
	arr = qualified(arr, CConst)
	if arr.Qualifiers() != CConst || arr.Elem.Qualifiers() != CConst || arr.Elem.Elem.Qualifiers() != CConst {
		t.Fatal("array qualifiers did not propagate")
	}
	clean := arr.Unqualified()
	if clean.Qualifiers() != 0 || clean.Elem.Elem.Qualifiers() != 0 || clean.Elem.Elem.Elem.Qualifiers() != CConst {
		t.Fatal("unqualifying array stripped wrong level")
	}
	param1 := FunctionType(TargetIntType, []IntParameter{{Typ: qualified(PointerTo(ci), CConst)}}, false)
	param2 := FunctionType(TargetIntType, []IntParameter{{Typ: PointerTo(ci)}}, false)
	param3 := FunctionType(TargetIntType, []IntParameter{{Typ: PointerTo(TargetIntType)}}, false)
	if !CompatibleCType(param1, param2) || CompatibleCType(param1, param3) {
		t.Fatal("incorrect function parameter compatibility")
	}
	inner := &CRecord{}
	if err := LayoutRecord(inner, []CMember{{Name: "x", Typ: ci}}); err != nil {
		t.Fatal(err)
	}
	innerArray, _ := ArrayOf(RecordType(inner), 2)
	outer := &CRecord{}
	if err := LayoutRecord(outer, []CMember{{Name: "x", Typ: innerArray}}); err != nil {
		t.Fatal(err)
	}
	pointerRecord := &CRecord{}
	if err := LayoutRecord(pointerRecord, []CMember{{Name: "p", Typ: PointerTo(ci)}}); err != nil {
		t.Fatal(err)
	}
	if RecordType(outer).isModifiable() || !RecordType(pointerRecord).isModifiable() || RecordType(&CRecord{}).isModifiable() || arr.isModifiable() {
		t.Fatal("incorrect record or array modifiability")
	}
}
