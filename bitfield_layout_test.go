package nyancc

import "testing"

func TestBitFieldDeclarations(t *testing.T) {
	for _, source := range []string{
		"struct S { unsigned x:1+2, :0, y:4; _Bool b:1; };",
		"union U { int x:2; unsigned :3; char c; };",
	} {
		if _, err := parseUnitTest(t, source); err != nil {
			t.Errorf("%s: %v", source, err)
		}
	}
	for _, source := range []string{
		"struct S { int x:0; };", "struct S { int x:-1; };", "struct S { int x:33; };", "struct S { _Bool x:2; };", "struct S { float x:2; };", "struct S { int *x:2; };", "struct S { int x:1; int x:2; };", "struct S { int x:1.0; };",
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
}
