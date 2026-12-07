package frontend

import "testing"

func TestTargetIntegerConversions(t *testing.T) {
	cases := []struct {
		a, b, want TargetInt
	}{
		{targetUChar, TargetUShort, TargetIntType},
		{TargetIntType, TargetUInt, TargetUInt},
		{TargetLong, TargetUInt, TargetLong},
		{TargetLongLong, TargetULong, targetULongLong},
		{TargetLong, TargetLongLong, TargetLongLong},
	}
	for _, c := range cases {
		for _, pair := range [][2]TargetInt{{c.a, c.b}, {c.b, c.a}} {
			if got := TargetCommonInt(pair[0], pair[1]); got != c.want {
				t.Errorf("%s, %s: got %s, want %s", pair[0].Name, pair[1].Name, got.Name, c.want.Name)
			}
		}
	}
}

func TestTargetShiftType(t *testing.T) {
	if got := targetShiftType(TargetUShort); got != TargetIntType {
		t.Errorf("unsigned short shift: got %s, want int", got.Name)
	}
	if got := targetShiftType(TargetUInt); got != TargetUInt {
		t.Errorf("unsigned int shift: got %s, want unsigned int", got.Name)
	}
}
