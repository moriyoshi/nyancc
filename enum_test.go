package nyancc

import (
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"testing"
)

func TestEnumDeclarations(t *testing.T) {
	for _, s := range []string{
		`enum Wide { A = -1, B = 4294967295U }; static_assert(A == -1); static_assert(B == 4294967295U);`,
		`enum E { A, B=4, C }; static_assert(C==5); enum E x; int f(void) { enum E y=B; return y+C; }`,
		`enum Qualified : const int { Q }; static_assert(sizeof(enum Qualified)==sizeof(int));`,
		`enum E : unsigned short; enum E : unsigned short { A=3, B }; static_assert(sizeof(enum E)==2); int f(void) { return B; }`,
		`enum E { A=1, B=2 }; enum E { B=2, A=1 };`,
		`enum E { A=1, B=4294967296, C=4 }; enum E { A=1, B=4294967296, C=sizeof(A)==sizeof(enum E) ? 4 : 5 };`,
		`enum E { A=1 }; int f(void) { enum E { A=2 }; return A; }`,
	} {
		if _, err := parseUnitTest(t, s); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	for _, s := range []string{
		`enum E { A }; int A;`, `enum E { A }; typedef int A;`, `enum E { A }; int x, A;`, `enum E : int x;`, `enum E : unsigned char { A=256 };`, `enum E : _BitInt(8) { A };`, `typedef unsigned _BitInt(16) T; enum E : T;`, `enum E { A }; struct E *x;`, `enum E;`, `enum E { A, A };`, `enum E { A=1 }; enum E { A=2 };`,
	} {
		if _, err := parseUnitTest(t, s); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
}
func TestEnumNative(t *testing.T) {
	requireJITHost(t)
	source := `enum Color { RED=7, BLUE, GREEN=20 }; enum Small : unsigned char { ONE=1, TWO }; enum Flag : bool { off, on }; int flag(void) { enum Flag x=42; return x; } int f(void) { enum Color c=BLUE; enum Small s=TWO; return c+GREEN+s+12; }
enum E { A=1, B=4294967296, C=4 }; enum E { A=1, B=4294967296, C=sizeof(A)==sizeof(enum E) ? 4 : 5 }; int redeclared_enum(void) { return C + 38; }
`
	prog, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, abi.C)
	if err != nil {
		t.Fatal(err)
	}
	defer prog.Close()
	assertProgramResult(t, prog, "f", 42)
	assertProgramResult(t, prog, "flag", 1)
	assertProgramResult(t, prog, "redeclared_enum", 42)
}
