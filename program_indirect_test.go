package nyancc

import (
	"math"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileProgramIndirectCalls(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	first := "typedef double Arithmetic(double, double);\n" +
		"double sum(double, double), multiply(double, double);\n" +
		"static Arithmetic *ops[2] = { &sum, multiply };\n" +
		"Arithmetic *select_op(int n) { return ops[n]; }\n" +
		"double entry(int n, double a, double b) { return select_op(n)(a,b); }\n" +
		"int increment(int v) { return v+1; }\n" +
		"int (*get_increment(void))(int) { return increment; }\n" +
		"void apply(int (*inc)(int), void *dst) { int *p=dst; *p=(*inc)(*p); return; }\n"
	second := "double sum(double a, double b) { return a+b; }\n" +
		"double multiply(double a, double b) { return a*b; }\n"
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := CompileProgram([]TranslationUnit{{Source: first}, {Source: second}}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer prog.Close()
			for i, numbers := range [][2]float64{{19, 23}, {6, 7}} {
				raw, err := prog.Call("entry", execution.Words(int32(i), numbers[0], numbers[1])...)
				if got := math.Float64frombits(uint64(raw)); err != nil || got != 42 {
					t.Fatalf("entry(%d) = %g, %v, want 42", i, got, err)
				}
			}
			p, err := prog.Call("get_increment")
			if p == 0 || err != nil {
				t.Fatalf("get_increment = %#x, %v, want nonnull function pointer", p, err)
			}
			n := int32(41)
			if _, err := prog.Call("apply", execution.Words(p, &n)...); err != nil || n != 42 {
				t.Fatalf("apply wrote %d, %v, want 42", n, err)
			}
		})
	}
}

func TestCompileFunctionTypedGoVoidEntry(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	code, err := CompileFunction("void note(int n) { (void)n; }\n", compile.TargetSpec{}, abi.Go)
	if err != nil {
		t.Fatal(err)
	}
	defer code.Close()
	var note func(int32)
	if err := code.Func(&note); err != nil {
		t.Fatal(err)
	}
	note(42)
}
