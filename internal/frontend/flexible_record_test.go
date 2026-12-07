package frontend

import "testing"

func TestFlexibleRecordLayout(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		array, err := ArrayOf(TargetDouble, 0)
		if err != nil {
			t.Fatal(err)
		}
		rec := &CRecord{}
		if err := LayoutRecordForTarget(rec, []CMember{{Name: "c", Typ: targetChar}, {Name: "d", Typ: array}}, TargetFor(arch)); err != nil {
			t.Fatal(err)
		}
		if rec.Bytes != 8 || rec.Alignment != 8 || rec.Fields[1].Offset != 8 || !rec.Fields[1].Flexible || !rec.Fields[1].Typ.isIncompleteArray() {
			t.Errorf("%s: incorrect flexible layout: %+v, member %+v", arch, rec, rec.Fields[1])
		}
		u := &CRecord{Union: true}
		if err := LayoutRecordForTarget(u, []CMember{{Name: "s", Typ: RecordType(rec)}}, TargetFor(arch)); err != nil {
			t.Fatal(err)
		}
		if !RecordType(u).ContainsFlexibleArray() || PointerTo(RecordType(u)).ContainsFlexibleArray() {
			t.Errorf("%s: incorrect recursive flexible array detection", arch)
		}
		chars, err := ArrayOf(targetChar, 0)
		if err != nil {
			t.Fatal(err)
		}
		padded := &CRecord{}
		if err := LayoutRecordForTarget(padded, []CMember{{Name: "n", Typ: TargetDouble}, {Name: "c", Typ: targetChar}, {Name: "a", Typ: chars}}, TargetFor(arch)); err != nil {
			t.Fatal(err)
		}
		if padded.Bytes != 16 || padded.Alignment != 8 || padded.Fields[2].Offset != 9 {
			t.Errorf("%s: incorrect flexible member before trailing padding: %+v", arch, padded)
		}
	}
}
