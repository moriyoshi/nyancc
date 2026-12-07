package frontend

import "testing"

func TestBitFieldNativeLayout(t *testing.T) {
	// The ARM cases also match a native GCC fixture for sizeof, alignment, and
	// the following char's offset. The AMD64 unnamed-field rule is SysV ABI.
	for _, tc := range []struct {
		arch              string
		fields            []CMember
		size, align, last int
	}{
		{"arm64", []CMember{{Name: "a", Typ: targetChar}, {Typ: TargetIntType, BitField: true, Bits: 0}, {Name: "c", Typ: targetChar}}, 8, 4, 4},
		{"amd64", []CMember{{Name: "a", Typ: targetChar}, {Typ: TargetIntType, BitField: true, Bits: 0}, {Name: "c", Typ: targetChar}}, 5, 1, 4},
		{"arm64", []CMember{{Name: "a", Typ: targetChar}, {Typ: TargetIntType, BitField: true, Bits: 1}, {Name: "c", Typ: targetChar}}, 4, 4, 2},
		{"amd64", []CMember{{Name: "a", Typ: targetChar}, {Typ: TargetIntType, BitField: true, Bits: 1}, {Name: "c", Typ: targetChar}}, 3, 1, 2},
		{"amd64", []CMember{{Name: "a", Typ: TargetIntType, BitField: true, Bits: 31}, {Name: "b", Typ: TargetIntType, BitField: true, Bits: 2}, {Name: "c", Typ: targetChar}}, 8, 4, 5},
	} {
		rec := &CRecord{}
		if err := LayoutRecordForTarget(rec, tc.fields, TargetFor(tc.arch)); err != nil {
			t.Fatal(err)
		}
		if rec.Bytes != tc.size || rec.Alignment != tc.align || rec.Fields[len(rec.Fields)-1].Offset != tc.last {
			t.Errorf("%s: got size=%d alignment=%d last=%d, want %d %d %d", tc.arch, rec.Bytes, rec.Alignment, rec.Fields[len(rec.Fields)-1].Offset, tc.size, tc.align, tc.last)
		}
	}
}

func TestBitFieldPositionsAndUnion(t *testing.T) {
	rec := &CRecord{}
	fields := []CMember{{Name: "a", Typ: TargetUInt, BitField: true, Bits: 6}, {Name: "b", Typ: TargetUInt, BitField: true, Bits: 11}, {Name: "c", Typ: TargetUInt, BitField: true, Bits: 20}}
	if err := LayoutRecordForTarget(rec, fields, TargetFor("amd64")); err != nil {
		t.Fatal(err)
	}
	for i, want := range [][2]int{{0, 0}, {0, 6}, {4, 0}} {
		if got := rec.Fields[i]; got.Offset != want[0] || got.Shift != want[1] {
			t.Errorf("field %d: got %d:%d, want %d:%d", i, got.Offset, got.Shift, want[0], want[1])
		}
	}
	u := &CRecord{Union: true}
	if err := LayoutRecordForTarget(u, []CMember{{Name: "a", Typ: TargetUInt, BitField: true, Bits: 1}, {Name: "b", Typ: TargetLong, BitField: true, Bits: 40}}, TargetFor("arm64")); err != nil {
		t.Fatal(err)
	}
	if u.Bytes != 8 || u.Alignment != 8 || u.Fields[1].Offset != 0 {
		t.Errorf("unexpected union layout: %+v", u)
	}
	if err := LayoutRecordForTarget(&CRecord{}, fields, TargetFor("riscv64")); err == nil {
		t.Error("unsupported bit-field target accepted")
	}
}
