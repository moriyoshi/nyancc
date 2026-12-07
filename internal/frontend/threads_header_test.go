package frontend

import "testing"

func TestThreadLocalBlockExternKeepsInternalLinkage(t *testing.T) {
	unit, err := parseUnitTest(t, `static thread_local int x; int f(void) { extern thread_local int x; return x; }`)
	if err != nil {
		t.Fatal(err)
	}
	if len(unit.Objects) != 1 || !unit.Objects[0].Internal || !unit.Objects[0].ThreadLocal {
		t.Fatalf("unexpected objects: %+v", unit.Objects)
	}
}
