package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

// 6.9.3 EXAMPLE 1 (the valid redeclarations) and EXAMPLE 2.
func TestAudit6xTentativeDefinitionExamples(t *testing.T) {
	auditRun(t, `
int i1 = 1;
static int i2 = 2;
extern int i3 = 3;
int i4;
static int i5;

int i1;
int i3;
int i4;

extern int i1;
extern int i2;
extern int i3;
extern int i4;
extern int i5;

int i[];
int j[];
int j[3];
struct T;
extern struct T tt;
struct T { int a; };
struct T tt2;
int f(void) {
	i[0] += 5;
	return i1 + i2 + i3 + i4 + i5 + i[0] + (int)(sizeof j / sizeof j[0]) + tt2.a;
}
`, 1+2+3+0+0+5+3+0)
}

// 6.9.3p2: an array of unknown size with only tentative definitions gets one
// element; the declaration is visible across translation units.
func TestAudit6xTentativeArrayOneElementAcrossUnits(t *testing.T) {
	requireJITHost(t)
	prog, err := CompileProgram([]TranslationUnit{
		{Source: "int i[];\nint f(void) { i[0] = 9; return 0; }\n"},
		{Source: "extern int i[1];\nint g(void) { return i[0] + (int)sizeof i; }\n"},
	}, compile.TargetSpec{}, abi.C)
	if err != nil {
		t.Fatal(err)
	}
	defer prog.Close()
	if _, err := prog.Call("f"); err != nil {
		t.Fatal(err)
	}
	assertProgramResult(t, prog, "g", 13)
}
