package nyancc

import (
	"encoding/binary"
	"github.com/nyanjit/nyancc/internal/frontend"
	"reflect"
	"testing"
)

func TestClassifyRecordARM64(t *testing.T) {
	makeRecord := func(union bool, fields ...frontend.CMember) frontend.CType {
		r := &frontend.CRecord{Union: union}
		if err := frontend.LayoutRecord(r, fields); err != nil {
			t.Fatal(err)
		}
		return frontend.RecordType(r)
	}
	array3, err := frontend.ArrayOf(frontend.TargetFloat, 3)
	if err != nil {
		t.Fatal(err)
	}
	array4, err := frontend.ArrayOf(frontend.TargetDouble, 4)
	if err != nil {
		t.Fatal(err)
	}
	int64type := frontend.CType{Name: "long", Width: 64}
	hfa := makeRecord(false, frontend.CMember{Name: "x", Typ: array3})
	union := makeRecord(true, frontend.CMember{Name: "x", Typ: frontend.TargetFloat}, frontend.CMember{Name: "y", Typ: hfa})
	cases := []struct {
		name string
		typ  frontend.CType
		want abiRecordClass
	}{
		{"nested union", makeRecord(false, frontend.CMember{Name: "u", Typ: union}), abiRecordClass{pieces: []abiRecordPiece{{offset: 0, size: 4, floating: true}, {offset: 4, size: 4, floating: true}, {offset: 8, size: 4, floating: true}}}},
		{"large hfa", makeRecord(false, frontend.CMember{Name: "a", Typ: array4}), abiRecordClass{pieces: []abiRecordPiece{{offset: 0, size: 8, floating: true}, {offset: 8, size: 8, floating: true}, {offset: 16, size: 8, floating: true}, {offset: 24, size: 8, floating: true}}}},
		{"mixed union", makeRecord(true, frontend.CMember{Name: "a", Typ: frontend.TargetDouble}, frontend.CMember{Name: "b", Typ: int64type}), abiRecordClass{pieces: []abiRecordPiece{{offset: 0, size: 8}}}},
		{"mixed struct", makeRecord(false, frontend.CMember{Name: "a", Typ: frontend.TargetFloat}, frontend.CMember{Name: "b", Typ: int64type}), abiRecordClass{pieces: []abiRecordPiece{{offset: 0, size: 8}, {offset: 8, size: 8}}}},
		{"large non-hfa", makeRecord(false, frontend.CMember{Name: "a", Typ: array3}, frontend.CMember{Name: "b", Typ: int64type}), abiRecordClass{memory: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := classifyRecordARM64(tc.typ)
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

func TestARM64LongDoubleCallPlan(t *testing.T) {
	ld := frontend.LongDoubleType(frontend.TargetFor("arm64"))
	array, err := frontend.ArrayOf(ld, 4)
	if err != nil {
		t.Fatal(err)
	}
	r := &frontend.CRecord{}
	if err := frontend.LayoutRecord(r, []frontend.CMember{{Name: "x", Typ: array}}); err != nil {
		t.Fatal(err)
	}
	hfa := frontend.RecordType(r)
	plan, err := planCall("arm64", hfa, []frontend.CType{ld, hfa})
	if err != nil {
		t.Fatal(err)
	}
	if plan.result.fp != 4 || len(plan.resultParts) != 4 {
		t.Fatalf("result plan: %+v", plan)
	}
	for i, p := range plan.resultParts {
		if p.offset != 16*i || p.packed != abiResultFP+16*i || p.size != 16 {
			t.Fatalf("result part %d: %+v", i, p)
		}
	}
	if p := plan.args[0].parts[0]; p.packed != vaCaptureFP || p.size != 16 {
		t.Fatalf("scalar argument: %+v", p)
	}
	for i, p := range plan.args[1].parts {
		if p.offset != 16*i || p.packed != vaCaptureFP+16*(i+1) || p.size != 16 {
			t.Fatalf("HFA part %d: %+v", i, p)
		}
	}
	args := []frontend.CType{ld, ld, ld, ld, ld, ld, ld, ld, frontend.TargetDouble, ld}
	plan, err = planCall("arm64", ld, args)
	if err != nil {
		t.Fatal(err)
	}
	if p := plan.args[9].parts[0]; p.packed != vaCaptureSize+16 || p.size != 16 {
		t.Fatalf("spilled quad alignment: %+v", p)
	}
}

func TestARM64AdaptersTransferQRegisters(t *testing.T) {
	result := abiRecordReturn{fp: 4}
	entry, _, err := variadicEntryARM64(1, result)
	if err != nil {
		t.Fatal(err)
	}
	outbound, _, err := outboundCallARM64(0, 8, 0, result)
	if err != nil {
		t.Fatal(err)
	}
	count := func(code []byte, opcode uint32) int {
		n := 0
		for i := 0; i+4 <= len(code); i += 4 {
			if binary.LittleEndian.Uint32(code[i:])&0xffc00000 == opcode {
				n++
			}
		}
		return n
	}
	if n := count(entry, 0x3d800000); n != 8 {
		t.Errorf("entry Q stores = %d, want 8", n)
	}
	if n := count(entry, 0x3dc00000); n != 4 {
		t.Errorf("entry Q loads = %d, want 4", n)
	}
	if n := count(outbound, 0x3dc00000); n != 8 {
		t.Errorf("outbound Q loads = %d, want 8", n)
	}
	if n := count(outbound, 0x3d800000); n != 4 {
		t.Errorf("outbound Q stores = %d, want 4", n)
	}
}

func TestLargeARM64OutboundAdapterSize(t *testing.T) {
	const words = 8193
	code, frame, err := outboundCallARM64(8, 8, words, abiRecordReturn{fp: 4})
	if err != nil {
		t.Fatal(err)
	}
	if len(code) > 512 {
		t.Errorf("adapter code = %d bytes; expected a compact loop", len(code))
	}
	if want := (words+1)*8 + 16; frame != want {
		t.Errorf("adapter stack frame = %d bytes; want %d", frame, want)
	}
}

func TestARM64OveralignedHomogeneousRecord(t *testing.T) {
	ld := frontend.LongDoubleType(frontend.TargetFor("arm64"))
	record := frontend.RecordType(&frontend.CRecord{Complete: true, Bytes: 32, Alignment: 32, Fields: []frontend.CMember{
		{Name: "x", Typ: ld}, {Name: "y", Typ: ld, Offset: 16},
	}})
	plan, err := planCall("arm64", record, []frontend.CType{record})
	if err != nil || plan.result.memory || plan.args[0].indirect || len(plan.args[0].parts) != 2 {
		t.Fatalf("plan = %+v, %v; want floating register argument and result", plan, err)
	}
	args := []frontend.CType{frontend.TargetDouble, frontend.TargetDouble, frontend.TargetDouble, frontend.TargetDouble, frontend.TargetDouble, frontend.TargetDouble, frontend.TargetDouble, frontend.TargetDouble, frontend.TargetLong, frontend.TargetLong, frontend.TargetLong, frontend.TargetLong, frontend.TargetLong, frontend.TargetLong, frontend.TargetLong, frontend.TargetLong, frontend.TargetLong, record}
	plan, err = planCall("arm64", frontend.TargetIntType, args)
	if err != nil || plan.args[17].parts[0].packed != vaCaptureSize+16 {
		t.Fatalf("spilled plan = %+v, %v; want 16-byte aligned stack argument", plan, err)
	}
}
