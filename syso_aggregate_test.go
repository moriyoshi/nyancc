package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"strings"
	"testing"
)

func TestSysoAggregateLayout(t *testing.T) {
	i := frontend.CType{Name: "int", Width: 32}
	tests := []struct {
		name, arch string
		rec        frontend.CRecord
		want       bool
	}{
		{"natural", "amd64", frontend.CRecord{Complete: true, Bytes: 8, Alignment: 4, Fields: []frontend.CMember{{Name: "a", Typ: i}, {Name: "b", Typ: i, Offset: 4}}}, true},
		{"interior-padding", "amd64", frontend.CRecord{Complete: true, Bytes: 8, Alignment: 4, Fields: []frontend.CMember{{Name: "a", Typ: frontend.CType{Name: "char", Width: 8}}, {Name: "b", Typ: i, Offset: 4}}}, true},
		{"packed", "amd64", frontend.CRecord{Complete: true, Bytes: 5, Alignment: 1, Fields: []frontend.CMember{{Name: "a", Typ: frontend.CType{Name: "char", Width: 8}}, {Name: "b", Typ: i, Offset: 1}}}, false},
		{"union", "amd64", frontend.CRecord{Complete: true, Union: true, Bytes: 4, Alignment: 4, Fields: []frontend.CMember{{Name: "a", Typ: i}}}, false},
		{"bitfield", "amd64", frontend.CRecord{Complete: true, Bytes: 4, Alignment: 4, Fields: []frontend.CMember{{Name: "a", Typ: i, BitField: true}}}, false},
		{"mixed-arm", "arm64", frontend.CRecord{Complete: true, Bytes: 16, Alignment: 8, Fields: []frontend.CMember{{Name: "a", Typ: i}, {Name: "b", Typ: frontend.TargetDouble, Offset: 8}}}, false},
		{"mixed-amd", "amd64", frontend.CRecord{Complete: true, Bytes: 16, Alignment: 8, Fields: []frontend.CMember{{Name: "a", Typ: frontend.CType{Name: "long", Width: 64}}, {Name: "b", Typ: frontend.TargetDouble, Offset: 8}}}, true},
		{"mixed-amd-padding", "amd64", frontend.CRecord{Complete: true, Bytes: 16, Alignment: 8, Fields: []frontend.CMember{{Name: "a", Typ: i}, {Name: "b", Typ: frontend.TargetDouble, Offset: 8}}}, false},
		{"float-arm", "arm64", frontend.CRecord{Complete: true, Bytes: 8, Alignment: 4, Fields: []frontend.CMember{{Name: "a", Typ: frontend.TargetFloat}, {Name: "b", Typ: frontend.TargetFloat, Offset: 4}}}, true},
		{"case-collision", "amd64", frontend.CRecord{Complete: true, Bytes: 8, Alignment: 4, Fields: []frontend.CMember{{Name: "a", Typ: i}, {Name: "A", Typ: i, Offset: 4}}}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newSysoAggregateTypes(tc.arch)
			got := r.goType(frontend.RecordType(&tc.rec))
			if (got != "") != tc.want {
				t.Fatalf("goType = %q, declarations %s", got, r.declarations())
			}
			if tc.want && (!strings.Contains(r.declarations(), "type NyanccStruct0 struct") || r.goType(frontend.RecordType(&tc.rec)) != got) {
				t.Fatal("registry did not retain type")
			}
		})
	}
}

func TestSysoAggregateCompatibleTags(t *testing.T) {
	i := frontend.CType{Name: "int", Width: 32}
	first := &frontend.CRecord{Tag: "pair", Complete: true, Bytes: 8, Alignment: 4, Fields: []frontend.CMember{{Name: "a", Typ: i}, {Name: "b", Typ: i, Offset: 4}}}
	second := &frontend.CRecord{Tag: "pair", Complete: true, Bytes: 8, Alignment: 4, Fields: []frontend.CMember{{Name: "a", Typ: i}, {Name: "b", Typ: i, Offset: 4}}}
	distinct := &frontend.CRecord{Tag: "other", Complete: true, Bytes: 8, Alignment: 4, Fields: []frontend.CMember{{Name: "a", Typ: i}, {Name: "b", Typ: i, Offset: 4}}}
	r := newSysoAggregateTypes("amd64")
	if a, b := r.goType(frontend.RecordType(first)), r.goType(frontend.RecordType(second)); a != "NyanccStruct0" || b != a {
		t.Fatalf("compatible tags produced %q and %q", a, b)
	}
	if a := r.goType(frontend.RecordType(distinct)); a != "NyanccStruct1" {
		t.Fatalf("distinct tag produced %q", a)
	}
}

func TestSysoAggregateMemoryLayout(t *testing.T) {
	i := frontend.CType{Name: "int", Width: 32}
	large := &frontend.CRecord{Complete: true, Bytes: 40, Alignment: 8}
	for n, name := range []string{"a", "b", "c", "d", "e"} {
		large.Fields = append(large.Fields, frontend.CMember{Name: name, Typ: frontend.TargetDouble, Offset: n * 8})
	}
	mixed := &frontend.CRecord{Complete: true, Bytes: 16, Alignment: 8, Fields: []frontend.CMember{{Name: "a", Typ: i}, {Name: "b", Typ: frontend.TargetDouble, Offset: 8}}}
	packed := &frontend.CRecord{Complete: true, Bytes: 12, Alignment: 4, Fields: []frontend.CMember{{Name: "a", Typ: i}, {Name: "b", Typ: frontend.TargetDouble, Offset: 4}}}
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			r := newSysoAggregateTypes(arch)
			for _, rec := range []*frontend.CRecord{large, mixed} {
				if got := r.goMemoryType(frontend.RecordType(rec)); got == "" {
					t.Fatal("valid memory layout rejected")
				}
				if got := r.goType(frontend.RecordType(rec)); got != "" {
					t.Fatalf("cached memory type accepted for registers: %s", got)
				}
			}
			if got := r.goMemoryType(frontend.RecordType(packed)); got != "" {
				t.Fatalf("packed layout accepted: %s", got)
			}
			ordinary := &frontend.CRecord{Complete: true, Bytes: 4, Alignment: 4, Fields: []frontend.CMember{{Name: "a", Typ: i}}}
			if a, b := r.goType(frontend.RecordType(ordinary)), r.goMemoryType(frontend.RecordType(ordinary)); a == "" || a != b {
				t.Fatalf("register and memory types differ: %q, %q", a, b)
			}
		})
	}
}

func TestSysoAggregateNestedMemoryLayout(t *testing.T) {
	i := frontend.CType{Name: "int", Width: 32}
	inner := &frontend.CRecord{Complete: true, Bytes: 4, Alignment: 4, Fields: []frontend.CMember{{Name: "value", Typ: i}}}
	array, err := frontend.ArrayOf(frontend.RecordType(inner), 3)
	if err != nil {
		t.Fatal(err)
	}
	outer := &frontend.CRecord{Complete: true, Bytes: 16, Alignment: 4, Fields: []frontend.CMember{{Name: "inner", Typ: frontend.RecordType(inner)}, {Name: "items", Typ: array, Offset: 4}}}
	r := newSysoAggregateTypes("amd64")
	name := r.goMemoryType(frontend.RecordType(outer))
	if name == "" || r.goType(frontend.RecordType(outer)) != "" {
		t.Fatalf("nested memory type %q or register guard failed", name)
	}
	innerName := r.goMemoryType(frontend.RecordType(inner))
	if innerName == "" || !strings.Contains(r.declarations(), "Items [3]"+innerName) || !strings.Contains(r.declarations(), "Inner "+innerName) {
		t.Fatalf("nested type not reused: %s", r.declarations())
	}
	if r.goType(frontend.RecordType(inner)) != innerName {
		t.Fatal("nested type differs from register type")
	}
	badArray := array
	badArray.Count = 0
	if r.goMemoryType(badArray) != "" {
		t.Fatal("accepted incomplete array")
	}
	union := &frontend.CRecord{Complete: true, Bytes: 4, Alignment: 4, Union: true, Fields: inner.Fields}
	if got := r.goMemoryType(frontend.RecordType(union)); got == "" || !strings.Contains(r.declarations(), "type "+got+" [4]byte") ||
		r.goType(frontend.RecordType(union)) != "" {
		t.Fatalf("union requires an opaque memory carrier: %s", r.declarations())
	}
	cycle := &frontend.CRecord{Complete: true, Bytes: 8, Alignment: 8}
	cycle.Fields = []frontend.CMember{{Name: "next", Typ: frontend.PointerTo(frontend.RecordType(cycle))}}
	if r.goMemoryType(frontend.RecordType(cycle)) == "" {
		t.Fatal("rejected recursive pointer")
	}
	cycle.Fields[0].Typ = frontend.RecordType(cycle)
	if r.goMemoryType(frontend.RecordType(cycle)) != "" {
		t.Fatal("accepted recursive value layout")
	}
}

func TestGoAggregateFieldNames(t *testing.T) {
	rec := &frontend.CRecord{Fields: []frontend.CMember{{Name: "value"}, {Name: "Value"}, {Name: "Value_"}, {Name: "_x"}, {Name: "Field5f78"}}}
	want := []string{"Value", "Value__", "Value_", "Field5f78_", "Field5f78"}
	got := goAggregateFieldNames(rec)
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("field %d: got %q, want %q", i, got[i], want[i])
		}
	}
}
