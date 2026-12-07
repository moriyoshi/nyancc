package nyancc

// Large-input stress: generated inputs at size n and 4n are compiled and the
// times compared. A linear implementation grows about 4x; more than 12x at
// the larger size (and over one second) is reported as quadratic behaviour.
// NYANCC_FUZZ_N scales the sizes.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func stressCompile(t *testing.T, src string, want int32) time.Duration {
	t.Helper()
	start := time.Now()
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
	return time.Since(start)
}

func stressCase(t *testing.T, name string, base int, gen func(n int) (string, int32), known ...string) {
	t.Run(name, func(t *testing.T) {
		requireJITHost(t)
		n := base * fuzzCount(1)
		var times [2]time.Duration
		for i, size := range []int{n, 4 * n} {
			src, want := gen(size)
			times[i] = stressCompile(t, src, want)
		}
		t.Logf("%s: n=%d %v, n=%d %v", name, n, times[0], 4*n, times[1])
		if times[1] > time.Second*slowFactor() && times[1] > 12*times[0] {
			if len(known) != 0 {
				t.Logf("known quadratic (%s): %v at n=%d, %v at n=%d", known[0], times[0], n, times[1], 4*n)
				return
			}
			t.Errorf("%s looks quadratic: %v at n=%d, %v at n=%d", name, times[0], n, times[1], 4*n)
		}
	})
}

func TestStressLargeInputs(t *testing.T) {
	skipOnILP32Host(t)
	stressCase(t, "long-sum", 5000, func(n int) (string, int32) {
		var b strings.Builder
		b.WriteString("int f(void) { return 0")
		for i := 0; i < n; i++ {
			b.WriteString(" + 1")
		}
		b.WriteString("; }\n")
		return b.String(), int32(n)
	})
	stressCase(t, "long-sum-variables", 2000, func(n int) (string, int32) {
		var b strings.Builder
		b.WriteString("int f(void) { int a = 1, b = 2; return a")
		for i := 0; i < n; i++ {
			b.WriteString(" + b")
		}
		b.WriteString("; }\n")
		return b.String(), int32(1 + 2*n)
	})
	stressCase(t, "paren-nesting", 1000, func(n int) (string, int32) {
		return "int f(void) { return " + strings.Repeat("(", n) + "7" + strings.Repeat(")", n) + "; }\n", 7
	})
	stressCase(t, "ternary-chain", 1000, func(n int) (string, int32) {
		var b strings.Builder
		b.WriteString("int f(void) { int x = 3; return ")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "x == %d ? %d : ", i+10, i)
		}
		b.WriteString("99; }\n")
		return b.String(), 99
	})
	stressCase(t, "ternary-chain-nontail", 1000, func(n int) (string, int32) {
		var b strings.Builder
		b.WriteString("int f(void) { int x = 3; int y = ")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "x == %d ? %d : ", i+10, i)
		}
		b.WriteString("99; return y; }\n")
		return b.String(), 99
	})
	stressCase(t, "unary-chain", 1000, func(n int) (string, int32) {
		return "int f(void) { int x = 5; return " + strings.Repeat("- ", n*2) + "x; }\n", 5
	})
	stressCase(t, "comma-chain", 2000, func(n int) (string, int32) {
		var b strings.Builder
		b.WriteString("int f(void) { int x = 0; return (")
		for i := 0; i < n; i++ {
			b.WriteString("x++, ")
		}
		b.WriteString("x); }\n")
		return b.String(), int32(n)
	})
	stressCase(t, "call-nesting", 100, func(n int) (string, int32) {
		n = min(n, 400) // nyanjit needs a stack frame beyond ~500 nested calls
		return "int g(int x) { return x + 1; }\nint f(void) { return " + strings.Repeat("g(", n) + "0" + strings.Repeat(")", n) + "; }\n", int32(n)
	})
	stressCase(t, "global-declarations", 3000, func(n int) (string, int32) {
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "int g%d = %d;\n", i, i)
		}
		fmt.Fprintf(&b, "int f(void) { return g%d + g0; }\n", n-1)
		return b.String(), int32(n - 1)
	})
	stressCase(t, "functions", 1000, func(n int) (string, int32) {
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "static int h%d(int x) { return x + %d; }\n", i, i%7)
		}
		b.WriteString("int f(void) { int s = 0;\n")
		for i := 0; i < n; i += 50 {
			fmt.Fprintf(&b, "s += h%d(1);\n", i)
		}
		b.WriteString("return s; }\n")
		want := int32(0)
		for i := 0; i < n; i += 50 {
			want += 1 + int32(i%7)
		}
		return b.String(), want
	})
	stressCase(t, "struct-members", 2000, func(n int) (string, int32) {
		var b strings.Builder
		b.WriteString("struct S {\n")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "  int m%d;\n", i)
		}
		fmt.Fprintf(&b, "};\nint f(void) { struct S s = { .m%d = 5 }; return s.m%d + (int)sizeof(struct S); }\n", n-1, n-1)
		return b.String(), int32(5 + 4*n)
	})
	stressCase(t, "enumerators", 3000, func(n int) (string, int32) {
		var b strings.Builder
		b.WriteString("enum E {\n")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "  K%d,\n", i)
		}
		fmt.Fprintf(&b, "};\nint f(void) { return K%d; }\n", n-1)
		return b.String(), int32(n - 1)
	})
	stressCase(t, "switch-cases", 1000, func(n int) (string, int32) {
		var b strings.Builder
		b.WriteString("int f(void) { int x = " + fmt.Sprint(n-1) + "; switch (x) {\n")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "case %d: return %d;\n", i, i*2)
		}
		b.WriteString("} return -1; }\n")
		return b.String(), int32(2 * (n - 1))
	})
	stressCase(t, "block-nesting", 500, func(n int) (string, int32) {
		return "int f(void) { int x = 0;" + strings.Repeat("{ x++;", n) + strings.Repeat("}", n) + " return x; }\n", int32(n)
	})
	stressCase(t, "generic-associations", 500, func(n int) (string, int32) {
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "struct S%d { int m; };\n", i)
		}
		b.WriteString("int f(void) { struct S0 *p = 0; return _Generic(p")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, ", struct S%d *: %d", i, i+1)
		}
		b.WriteString("); }\n")
		return b.String(), 1
	})
	stressCase(t, "locals", 1500, func(n int) (string, int32) {
		var b strings.Builder
		b.WriteString("int f(void) { int s = 0;\n")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "int v%d = %d; s += v%d;\n", i, i%10, i)
		}
		b.WriteString("return s; }\n")
		want := int32(0)
		for i := 0; i < n; i++ {
			want += int32(i % 10)
		}
		return b.String(), want
	})
	stressCase(t, "long-string-literal", 100000, func(n int) (string, int32) {
		return "int f(void) { static const char s[] = \"" + strings.Repeat("abcdefghij", n/10) + "\"; return (int)sizeof s; }\n", int32(n/10*10 + 1)
	})
	stressCase(t, "adjacent-string-literals", 3000, func(n int) (string, int32) {
		var b strings.Builder
		b.WriteString("int f(void) { static const char s[] =\n")
		for i := 0; i < n; i++ {
			b.WriteString("\"abcd\"\n")
		}
		b.WriteString("; return (int)sizeof s; }\n")
		return b.String(), int32(4*n + 1)
	})
	stressCase(t, "many-macros", 2000, func(n int) (string, int32) {
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "#define M%d %d\n", i, i)
		}
		fmt.Fprintf(&b, "int f(void) { return M%d; }\n", n-1)
		return b.String(), int32(n - 1)
	})
	stressCase(t, "macro-chain", 1000, func(n int) (string, int32) {
		var b strings.Builder
		b.WriteString("#define C0 1\n")
		for i := 1; i < n; i++ {
			fmt.Fprintf(&b, "#define C%d (C%d + 1)\n", i, i-1)
		}
		fmt.Fprintf(&b, "int f(void) { return C%d; }\n", n-1)
		return b.String(), int32(n)
	})
	stressCase(t, "function-macro-nesting", 300, func(n int) (string, int32) {
		return "#define ID(x) x\nint f(void) { return " + strings.Repeat("ID(", n) + "3" + strings.Repeat(")", n) + "; }\n", 3
	})
	stressCase(t, "macro-many-arguments", 2000, func(n int) (string, int32) {
		var b strings.Builder
		b.WriteString("#define COUNT(...) sizeof((int[]){ __VA_ARGS__ }) / sizeof(int)\nint f(void) { return (int)(COUNT(")
		for i := 0; i < n; i++ {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString("1")
		}
		b.WriteString(")); }\n")
		return b.String(), int32(n)
	})
	stressCase(t, "macro-stringify-long", 20000, func(n int) (string, int32) {
		var b strings.Builder
		b.WriteString("#define S(...) #__VA_ARGS__\nint f(void) { return (int)sizeof S(")
		for i := 0; i < n; i++ {
			b.WriteString("a ")
		}
		b.WriteString("); }\n")
		return b.String(), int32(2*n - 1 + 1)
	})
	stressCase(t, "elif-chain", 3000, func(n int) (string, int32) {
		var b strings.Builder
		fmt.Fprintf(&b, "#define V %d\n#if V == -1\n#define R -1\n", n-1)
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "#elif V == %d\n#define R %d\n", i, i)
		}
		b.WriteString("#else\n#define R -2\n#endif\nint f(void) { return R; }\n")
		return b.String(), int32(n - 1)
	})
	stressCase(t, "nested-ifdef", 1000, func(n int) (string, int32) {
		var b strings.Builder
		for i := 0; i < n; i++ {
			b.WriteString("#if 1\n")
		}
		b.WriteString("int f(void) { return 4; }\n")
		for i := 0; i < n; i++ {
			b.WriteString("#endif\n")
		}
		return b.String(), 4
	})
	stressCase(t, "long-pp-expression", 2000, func(n int) (string, int32) {
		var b strings.Builder
		b.WriteString("#if 0")
		for i := 0; i < n; i++ {
			b.WriteString(" + 1")
		}
		fmt.Fprintf(&b, " == %d\nint f(void) { return 1; }\n#else\nint f(void) { return 0; }\n#endif\n", n)
		return b.String(), 1
	})
	stressCase(t, "many-labels-goto", 1000, func(n int) (string, int32) {
		var b strings.Builder
		b.WriteString("int f(void) { int x = 0; goto L0;\n")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "L%d: x++; goto L%d;\n", i, i+1)
		}
		fmt.Fprintf(&b, "L%d: return x; }\n", n)
		return b.String(), int32(n)
	})
	stressCase(t, "long-initializer-list", 20000, func(n int) (string, int32) {
		var b strings.Builder
		b.WriteString("static const int a[] = {")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "%d,", i%10)
		}
		b.WriteString("};\nint f(void) { return (int)(sizeof a / sizeof a[0]); }\n")
		return b.String(), int32(n)
	})
	stressCase(t, "many-parameters", 300, func(n int) (string, int32) {
		var b strings.Builder
		b.WriteString("static int g(")
		for i := 0; i < n; i++ {
			if i > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(&b, "int p%d", i)
		}
		fmt.Fprintf(&b, ") { return p0 + p%d; }\nint f(void) { return g(", n-1)
		for i := 0; i < n; i++ {
			if i > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(&b, "%d", i)
		}
		b.WriteString("); }\n")
		return b.String(), int32(n - 1)
	})
	stressCase(t, "long-identifier", 20000, func(n int) (string, int32) {
		id := strings.Repeat("x", n)
		return fmt.Sprintf("int f(void) { int %s = 3; return %s; }\n", id, id), 3
	})
	stressCase(t, "many-comments", 20000, func(n int) (string, int32) {
		return strings.Repeat("/* c */ // line\n", n) + "int f(void) { return 2; }\n", 2
	})
	stressCase(t, "many-typedefs", 2000, func(n int) (string, int32) {
		var b strings.Builder
		b.WriteString("typedef int T0;\n")
		for i := 1; i < n; i++ {
			fmt.Fprintf(&b, "typedef T%d T%d;\n", i-1, i)
		}
		fmt.Fprintf(&b, "int f(void) { T%d x = 6; return x; }\n", n-1)
		return b.String(), 6
	})
}
