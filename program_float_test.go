package nyancc

import (
	"math"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileProgramFloatingABI(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	sources := []TranslationUnit{
		{Source: "double helper(float, double, int);\n" +
			"static double bias = 0x1.4p1 + 3;\n" +
			"double direct(int n, float x, double y) { float q=x+0.25f; return q*y+n; }\n" +
			"double gateway(int n) { float a[2]={1.0f,2.5f}; return helper(a[1],bias,n); }\n" +
			"double bridge(float x, double y, int n) { return helper(x,y,n); }\n" +
			"static float current=0.75f;\nfloat step(float x) { return current += x; }\n" +
			"int truncate(float x) { unsigned char c=(unsigned char)x; return c; }\n" +
			"int truths(double x) { return !x + (x!=x)*2 + (x ? 4 : 0); }\n"},
		{Source: "double helper(float x, double y, int n) { return x*2 + y*2 + n; }\n"},
	}
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := CompileProgram(sources, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer prog.Close()
			checkDouble := func(name string, args ...uintptr) {
				t.Helper()
				raw, err := prog.Call(name, args...)
				if err != nil {
					t.Fatal(err)
				}
				if got := math.Float64frombits(uint64(raw)); got != 42 {
					t.Fatalf("%s returned %g, want 42", name, got)
				}
			}
			checkDouble("direct", execution.Words(int32(32), float32(2.25), float64(4))...)
			checkDouble("gateway", execution.Words(int32(26))...)
			checkDouble("bridge", execution.Words(float32(2.5), float64(5.5), int32(26))...)
			raw, err := prog.Call("step", execution.Words(float32(0.25))...)
			if err != nil || math.Float32frombits(uint32(raw)) != 1 {
				t.Fatalf("step returned %g, %v, want 1", math.Float32frombits(uint32(raw)), err)
			}
			assertProgramResult(t, prog, "truncate", 42, execution.Words(float32(42.75))...)
			assertProgramResult(t, prog, "truths", 1, execution.Words(math.Copysign(0, -1))...)
			assertProgramResult(t, prog, "truths", 6, execution.Words(math.NaN())...)
			assertProgramResult(t, prog, "truths", 4, execution.Words(float64(2))...)
		})
	}
}

func TestCompileFunctionTypedGoFloatEntry(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	code, err := CompileFunction("float sum(float x, int n) { return x+n; }\n", compile.TargetSpec{}, abi.Go)
	if err != nil {
		t.Fatal(err)
	}
	defer code.Close()
	var sum func(float32, int32) float32
	if err := code.Func(&sum); err != nil {
		t.Fatal(err)
	}
	if got := sum(1.25, 41); got != 42.25 {
		t.Fatalf("sum returned %g, want 42.25", got)
	}
}
