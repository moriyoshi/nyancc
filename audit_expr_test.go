package nyancc

import (
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

// auditRun compiles source through both entry ABIs and checks that f()
// returns want.
func auditRun(t *testing.T, source string, want int32) {
	t.Helper()
	requireJITHost(t)
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer prog.Close()
			assertProgramResult(t, prog, "f", want)
		})
	}
}

// A named enum specifier followed by a colon that is not an enum-type-specifier
// of a definition or standalone declaration is a reference to that type, as in
// a generic association.
func TestAuditEnumTagInGenericAssociation(t *testing.T) {
	auditRun(t, "enum E { A = 1 }; enum F : char { B = 2 };\n"+
		"int f(void) { enum E e = A; enum F g = B; return _Generic(e, enum E: 10, default: 0) + "+
		"_Generic(g, enum F: 5, default: 0) + _Generic(g, enum F : 1, default: 0) * 0; }\n", 15)
}

// A function whose body never falls off the end and has no return statement
// still needs a well formed program.
func TestAuditInfiniteLoopOnlyFunction(t *testing.T) {
	auditRun(t, "void spin(void) { for (;;); }\n"+
		"int idle(void) { for (;;) {} }\n"+
		"struct S { int a[10]; };\nstruct S big(void) { for (;;); }\n"+
		"int f(void) { if (0) { spin(); idle(); big(); } return 7; }\n", 7)
}

// void is an incomplete object type, so relational comparison of pointers to
// (qualified) void and to incomplete structure types is valid (6.5.9).
func TestAuditRelationalVoidPointers(t *testing.T) {
	auditRun(t, "struct S;\n"+
		"int f(void) { int a[2]; void *p = a, *q = a + 1; const void *c = p; struct S *s = 0, *u = 0;\n"+
		"  if (!(p < q) || !(q > p) || !(p <= q) || q <= p || p >= q) return 1;\n"+
		"  if (!(c < q)) return 2; if (s < u) return 3; if (!(s <= u)) return 4; return 0; }\n", 0)
}

// A deeply nested chain of calls exceeds what the stackless Go-ABI lowering
// can allocate; the entry must fall back to the C body instead of failing.
func TestAuditDeeplyNestedCallsGoEntry(t *testing.T) {
	const depth = 200
	expr := strings.Repeat("inc(", depth) + "0" + strings.Repeat(")", depth)
	auditRun(t, "int inc(int x) { return x + 1; }\nint f(void) { return "+expr+"; }\n", depth)
}
