package frontend

import "testing"

func TestAnonymousMemberPathAndLayout(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		inner := &CRecord{}
		if err := LayoutRecordForTarget(inner, []CMember{{Name: "x", Typ: TargetIntType}, {Name: "y", Typ: TargetIntType}}, TargetFor(arch)); err != nil {
			t.Fatal(err)
		}
		u := &CRecord{Union: true}
		qualified, err := qualifyCType(RecordType(inner), CConst)
		if err != nil {
			t.Fatal(err)
		}
		if err := LayoutRecordForTarget(u, []CMember{{Anonymous: true, Typ: qualified}, {Name: "z", Typ: TargetLong}}, TargetFor(arch)); err != nil {
			t.Fatal(err)
		}
		outer := &CRecord{}
		if err := LayoutRecordForTarget(outer, []CMember{{Name: "c", Typ: targetChar}, {Anonymous: true, Typ: RecordType(u)}}, TargetFor(arch)); err != nil {
			t.Fatal(err)
		}
		typ := RecordType(outer)
		path := typ.memberPath("y")
		if len(path) != 3 || path[0] != 1 || path[1] != 0 || path[2] != 1 {
			t.Errorf("%s: wrong path %v", arch, path)
		}
		m, ok := typ.member("y")
		if !ok || m.Offset != 12 || m.Typ.Qualifiers()&CConst == 0 || outer.Bytes != 16 {
			t.Errorf("%s: wrong member %+v or layout %+v", arch, m, outer)
		}
		if typ.memberPath("") != nil || typ.memberPath("absent") != nil {
			t.Errorf("%s: nonexistent member found", arch)
		}
	}
}
