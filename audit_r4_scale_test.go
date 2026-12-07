package nyancc

// Scalability regressions from audit round 4: inputs that were quadratic in
// macro nesting depth or block depth, and generated functions that exceeded
// nyanjit's per-function frame budget although few values were live at once.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func r4Within(t *testing.T, limit time.Duration, what string, run func()) {
	t.Helper()
	start := time.Now()
	run()
	if elapsed := time.Since(start); elapsed > limit*slowFactor() {
		t.Errorf("%s took %v, want under %v", what, elapsed, limit)
	}
}

func r4Run(t *testing.T, src string, want int32) {
	t.Helper()
	requireJITHost(t)
	prog, err := CompileProgram([]TranslationUnit{{Source: src}}, compile.TargetSpec{}, abi.C)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	defer prog.Close()
	got, err := prog.Call("f")
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if int32(got) != want {
		t.Fatalf("f() = %d, want %d", int32(got), want)
	}
}

func TestAuditR4DeepBlockNesting(t *testing.T) {
	requireJITHost(t)
	const depth = 8000
	src := "int f(void) { int x = 0;" + strings.Repeat("{ x++;", depth) + strings.Repeat("}", depth) + " return x; }\n"
	r4Within(t, 10*time.Second, "nested blocks", func() { r4Run(t, src, depth) })
	// Identifiers resolve to the innermost declaration through empty and
	// occupied scopes alike, and typedef names are found past empty blocks.
	r4Run(t, `
typedef int T;
int f(void) {
  int x = 1;
  { { { int x = 2; { { T y = x; { typedef long T; T z = 4; x += (int)sizeof(T); { x += y + z; } } } } } } }
  return x;
}
`, 1)
}

func TestAuditR4ManyGenericAssociations(t *testing.T) {
	requireJITHost(t)
	const n = 3000
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "struct S%d { int m; };\n", i)
	}
	fmt.Fprintf(&b, "int f(void) { struct S%d *p = 0; return _Generic(p", n-1)
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, ", struct S%d *: %d", i, i)
	}
	b.WriteString(", default: -1); }\n")
	r4Within(t, 10*time.Second, "_Generic", func() { r4Run(t, b.String(), n-1) })
	// Compatible types still collide, whatever order they appear in.
	for _, src := range []string{
		"typedef int T; int f(void) { return _Generic(1, int: 1, T: 2); }",
		"enum E { A }; int f(void) { return _Generic(1, enum E: 1, unsigned: 3, unsigned int: 2); }",
		"int f(void) { return _Generic(1, int(*)(int, ...): 1, int(*)(int, ...): 2); }",
	} {
		if _, err := CompileProgram([]TranslationUnit{{Source: src}}, compile.TargetSpec{}, abi.C); err == nil {
			t.Errorf("compatible associations accepted: %s", src)
		}
	}
}

// Every for-init variable is a separate object, but only one is live at a
// time; they must not each take a frame slot.
func TestAuditR4SequentialLoopVariables(t *testing.T) {
	for _, n := range []int{2000, 8000} {
		var b strings.Builder
		b.WriteString("int g(int x) { return x; }\nint f(void) { int s = 0;\n")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "for (int i%d = 0; i%d < 2; i%d++) s += g(1);\n", i, i, i)
		}
		b.WriteString("return s; }\n")
		r4Run(t, b.String(), int32(2*n))
	}
	var b strings.Builder
	b.WriteString("int g(int x) { return x; }\nint f(void) { int s = 0;\n")
	for i := 0; i < 3000; i++ {
		fmt.Fprintf(&b, "{ int a = g(%d); double d = a * 0.5; long l = a; s += a + (int)d + (int)l; }\n", i%7)
	}
	b.WriteString("return s; }\n")
	want := int32(0)
	for i := 0; i < 3000; i++ {
		a := int32(i % 7)
		want += a + a/2 + a
	}
	r4Run(t, b.String(), want)
}

// Variables of closed scopes share homes; a value must never leak between
// them or into an enclosing variable of the same type.
func TestAuditR4ScopeSlotReuse(t *testing.T) {
	r4Run(t, `
int g(int x) { return x; }
int f(void) {
  int outer = 100;
  int total = 0;
  for (int i = 0; i < 3; i++) {
    int a = g(i);
    { int b = a + 1; total += b; }
    { int c; c = 10; total += c; { int d = c + 1; total += d; } }
    { long e = 5; double h = 2.5; total += (int)(e + h); }
    { int k = g(7); total += k; }
  }
  for (int j = 0; j < 2; j++) { int m = j * 3; total += m; }
  if (outer != 100) return -1;
  return total + outer;
}
`, 100+(0+1)+(1+1)+(2+1)+3*(10+11+7+7)+3)
	// Jumping back reuses the shared slot with a fresh initialiser.
	r4Run(t, `
int f(void) {
  int n = 0, s = 0;
again:
  { int a = n * 2; s += a; }
  { int b = 5; s += b; }
  if (++n < 4) goto again;
  return s;
}
`, (0+2+4+6)+20)
}

func TestAuditR4NestedCallDepth(t *testing.T) {
	for _, n := range []int{600, 2000} {
		src := "int g(int x) { return x + 1; }\nint f(void) { return " + strings.Repeat("g(", n) + "0" + strings.Repeat(")", n) + "; }\n"
		r4Run(t, src, int32(n))
	}
	// A direct callee is looked up after its arguments; evaluation order,
	// argument values and an indirect callee are unchanged.
	r4Run(t, `
int log_[8]; int top;
int rec(int v) { log_[top++] = v; return v; }
int add(int a, int b) { return a * 10 + b; }
int (*fp)(int, int) = add;
int f(void) {
  int r = add(rec(1), add(rec(2), rec(3)));
  int q = fp(rec(4), fp(rec(5), rec(6)));
  return r == 1 * 10 + 23 && q == 4 * 10 + 56 && top == 6 ? 1 : 0;
}
`, 1)
}
