package frontend

import "testing"

func TestSwitchParsing(t *testing.T) {
	f, err := parseFunctionTest(t, `int f(unsigned char n) {
		switch (n) { case 1: case 2: int x = 3; x++; default: break; case 4: }
		return 0;
	}`)
	if err != nil {
		t.Fatal(err)
	}
	s := f.Statements[0]
	if s.Op != "switch" || s.Expr.Typ != TargetIntType || s.ThenBranch.Op != "block" {
		t.Fatalf("switch: %#v", s)
	}
	items := s.ThenBranch.Statements
	want := []string{"case", "case", "decl", "expr", "default", "break", "case"}
	if len(items) != len(want) {
		t.Fatalf("items: %#v", items)
	}
	for i, op := range want {
		if items[i].Op != op {
			t.Fatalf("item %d: got %s, want %s", i, items[i].Op, op)
		}
	}
	if items[0].CaseValue != 1 || items[1].CaseValue != 2 || items[6].CaseValue != 4 {
		t.Fatal("wrong case values")
	}
}
