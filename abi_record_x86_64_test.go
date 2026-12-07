package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"reflect"
	"testing"
)

func TestClassifyRecordAMD64(t *testing.T) {
	makeRecord := func(union bool, fields ...frontend.CMember) frontend.CType {
		r := &frontend.CRecord{Union: union}
		if err := frontend.LayoutRecord(r, fields); err != nil {
			t.Fatal(err)
		}
		return frontend.RecordType(r)
	}
	int64type := frontend.CType{Name: "long", Width: 64}
	int32type := frontend.CType{Name: "int", Width: 32}
	array, err := frontend.ArrayOf(frontend.TargetFloat, 3)
	if err != nil {
		t.Fatal(err)
	}
	inner := makeRecord(false, frontend.CMember{Name: "x", Typ: frontend.TargetDouble}, frontend.CMember{Name: "y", Typ: int32type})
	tests := []struct {
		name string
		typ  frontend.CType
		want abiRecordClass
	}{
		{"mixed", inner, abiRecordClass{pieces: []abiRecordPiece{{offset: 0, size: 8, floating: true}, {offset: 8, size: 8}}}},
		{"float array", makeRecord(false, frontend.CMember{Name: "x", Typ: array}), abiRecordClass{pieces: []abiRecordPiece{{offset: 0, size: 8, floating: true}, {offset: 8, size: 4, floating: true}}}},
		{"union merge", makeRecord(true, frontend.CMember{Name: "x", Typ: frontend.TargetDouble}, frontend.CMember{Name: "y", Typ: int64type}), abiRecordClass{pieces: []abiRecordPiece{{offset: 0, size: 8}}}},
		{"nested", makeRecord(false, frontend.CMember{Name: "x", Typ: inner}), abiRecordClass{pieces: []abiRecordPiece{{offset: 0, size: 8, floating: true}, {offset: 8, size: 8}}}},
		{"large", makeRecord(false, frontend.CMember{Name: "x", Typ: inner}, frontend.CMember{Name: "y", Typ: int64type}), abiRecordClass{memory: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := classifyRecordAMD64(tt.typ)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
	// An explicitly unaligned member must use MEMORY even when the record fits.
	unaligned := frontend.RecordType(&frontend.CRecord{Complete: true, Bytes: 8, Alignment: 1, Fields: []frontend.CMember{{Name: "x", Typ: int32type, Offset: 1}}})
	got, err := classifyRecordAMD64(unaligned)
	if err != nil || !got.memory {
		t.Fatalf("unaligned: got %+v, %v", got, err)
	}
}

func TestClassifyRecordAMD64X87(t *testing.T) {
	ld := frontend.CType{Name: "long double", Kind: frontend.CFloating, Width: 128}
	makeRecord := func(union bool, fields ...frontend.CMember) frontend.CType {
		r := &frontend.CRecord{Union: union}
		if err := frontend.LayoutRecord(r, fields); err != nil {
			t.Fatal(err)
		}
		return frontend.RecordType(r)
	}
	tests := []struct {
		name        string
		typ         frontend.CType
		x87, memory bool
	}{
		{"single", makeRecord(false, frontend.CMember{Name: "x", Typ: ld}), true, false},
		{"union with integer", makeRecord(true, frontend.CMember{Name: "x", Typ: ld}, frontend.CMember{Name: "i", Typ: frontend.TargetLong}), false, true},
		{"union with double", makeRecord(true, frontend.CMember{Name: "x", Typ: ld}, frontend.CMember{Name: "d", Typ: frontend.TargetDouble}), false, true},
		{"large", makeRecord(false, frontend.CMember{Name: "x", Typ: ld}, frontend.CMember{Name: "i", Typ: frontend.TargetIntType}), false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := classifyRecordAMD64(tt.typ)
			if err != nil || got.x87 != tt.x87 || got.memory != tt.memory {
				t.Fatalf("got %+v, %v; want x87=%v memory=%v", got, err, tt.x87, tt.memory)
			}
		})
	}
}

func TestAMD64OveralignedRecordStackPlan(t *testing.T) {
	for _, alignment := range []int{32, 64} {
		record := frontend.RecordType(&frontend.CRecord{Complete: true, Bytes: alignment, Alignment: alignment, Fields: []frontend.CMember{{Name: "x", Typ: frontend.TargetIntType}}})
		args := []frontend.CType{frontend.TargetLong, frontend.TargetLong, frontend.TargetLong, frontend.TargetLong, frontend.TargetLong, frontend.TargetLong, frontend.TargetLong, record, frontend.TargetLong}
		plan, err := planCall("amd64", frontend.TargetIntType, args)
		if err != nil {
			t.Fatal(err)
		}
		if plan.registers.stackAlign != alignment || plan.args[7].parts[0].packed != vaCaptureSize+alignment || plan.args[8].parts[0].packed != vaCaptureSize+2*alignment {
			t.Fatalf("alignment %d: unexpected plan %+v", alignment, plan)
		}
		code, frame, err := outboundCallAMD64(plan.registers.gp, plan.registers.fp, plan.registers.stack, plan.registers.stackAlign, plan.result)
		if err != nil || len(code) == 0 || frame < plan.registers.stack*8+16+alignment-1 {
			t.Fatalf("alignment %d: code length %d, frame %d, error %v", alignment, len(code), frame, err)
		}
	}
}
