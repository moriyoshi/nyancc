package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"reflect"
	"testing"
)

func TestComplexABIPlans(t *testing.T) {
	for _, tc := range []struct {
		arch      string
		component frontend.CType
		pieces    []abiRecordPiece
		x87       bool
	}{
		{"amd64", frontend.TargetFloat, []abiRecordPiece{{size: 8, floating: true}}, false},
		{"amd64", frontend.TargetDouble, []abiRecordPiece{{size: 8, floating: true}, {offset: 8, size: 8, floating: true}}, false},
		{"amd64", frontend.LongDoubleType(frontend.TargetFor("amd64")), []abiRecordPiece{{size: 16}, {offset: 16, size: 16}}, true},
		{"arm64", frontend.TargetFloat, []abiRecordPiece{{size: 4, floating: true}, {offset: 4, size: 4, floating: true}}, false},
		{"arm64", frontend.TargetDouble, []abiRecordPiece{{size: 8, floating: true}, {offset: 8, size: 8, floating: true}}, false},
		{"arm64", frontend.LongDoubleType(frontend.TargetFor("arm64")), []abiRecordPiece{{size: 16, floating: true}, {offset: 16, size: 16, floating: true}}, false},
	} {
		t.Run(tc.arch+"/"+tc.component.Name, func(t *testing.T) {
			typ := frontend.ComplexType(tc.component)
			class, err := classifyRecord(tc.arch, typ)
			if err != nil || !reflect.DeepEqual(class.pieces, tc.pieces) || class.x87 != tc.x87 || class.x87Complex != tc.x87 {
				t.Fatalf("classification = %+v, %v", class, err)
			}
			plan, err := planCall(tc.arch, typ, []frontend.CType{typ})
			if err != nil {
				t.Fatal(err)
			}
			if tc.x87 && (!plan.result.x87Complex || len(plan.resultParts) != 2 || plan.resultParts[1].packed != abiResultFP+16 || len(plan.args[0].parts) != 1 || plan.args[0].parts[0].packed < vaCaptureSize) {
				t.Fatalf("complex x87 plan = %+v", plan)
			}
		})
	}
}

func TestComplexNestedAggregateABI(t *testing.T) {
	makeRecord := func(fields ...frontend.CMember) frontend.CType {
		r := &frontend.CRecord{}
		if err := frontend.LayoutRecord(r, fields); err != nil {
			t.Fatal(err)
		}
		return frontend.RecordType(r)
	}
	cf := frontend.ComplexType(frontend.TargetFloat)
	cd := frontend.ComplexType(frontend.TargetDouble)
	for _, tc := range []struct {
		name, arch string
		typ        frontend.CType
		want       abiRecordClass
	}{
		{"amd64 packed", "amd64", makeRecord(frontend.CMember{Name: "z", Typ: cf}, frontend.CMember{Name: "f", Typ: frontend.TargetFloat}), abiRecordClass{pieces: []abiRecordPiece{{size: 8, floating: true}, {offset: 8, size: 4, floating: true}}}},
		{"amd64 large", "amd64", makeRecord(frontend.CMember{Name: "z", Typ: cd}, frontend.CMember{Name: "f", Typ: frontend.TargetDouble}), abiRecordClass{memory: true}},
		{"arm64 homogeneous", "arm64", makeRecord(frontend.CMember{Name: "z", Typ: cf}, frontend.CMember{Name: "f", Typ: frontend.TargetFloat}), abiRecordClass{pieces: []abiRecordPiece{{size: 4, floating: true}, {offset: 4, size: 4, floating: true}, {offset: 8, size: 4, floating: true}}}},
		{"arm64 mixed", "arm64", makeRecord(frontend.CMember{Name: "z", Typ: cf}, frontend.CMember{Name: "i", Typ: frontend.CType{Name: "int", Width: 32}}), abiRecordClass{pieces: []abiRecordPiece{{size: 8}, {offset: 8, size: 4}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := classifyRecord(tc.arch, tc.typ)
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}
