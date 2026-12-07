//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"math"
	"runtime"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileProgramWideFixedScalar(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	const source = `
double wide(long a, double x, long b, double y, long c, double z,
            long d, double u, long e, double v, long f, double w,
            long g, double p, long h, double q, long i, double r,
            long j, double s) {
    return a + 2*b + 3*c + 4*d + 5*e + 6*f + 7*g + 8*h + 9*i + 10*j +
           x + 2*y + 3*z + 4*u + 5*v + 6*w + 7*p + 8*q + 9*r + 10*s;
}
double call_wide(void) {
    return wide(1, 0.5, 2, 1.5, 3, 2.5, 4, 3.5, 5, 4.5,
                6, 5.5, 7, 6.5, 8, 7.5, 9, 8.5, 10, 9.5);
}
`
	const want = 742.5
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, tc.flavor)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			check := func(name string, word uintptr, err error) {
				t.Helper()
				if got := math.Float64frombits(uint64(word)); err != nil || got != want {
					t.Fatalf("%s = %g, %v; want %g", name, got, err, want)
				}
			}
			t.Run("program_call", func(t *testing.T) {
				var args []uintptr
				for i := 1; i <= 10; i++ {
					args = append(args, uintptr(i), uintptr(math.Float64bits(float64(i)-0.5)))
				}
				word, err := p.Call("wide", args...)
				check("wide", word, err)
				if _, err := p.CallVariadic("wide", args); err == nil {
					t.Error("CallVariadic accepted a fixed-signature function")
				}
			})
			t.Run("generated_c_call", func(t *testing.T) {
				word, err := p.Call("call_wide")
				check("call_wide", word, err)
			})
			t.Run("native_c_entry", func(t *testing.T) {
				address, err := p.native.codes["wide"].EntryAddress()
				if err != nil {
					t.Fatal(err)
				}
				var call func(int64, float64, int64, float64, int64, float64, int64, float64, int64, float64,
					int64, float64, int64, float64, int64, float64, int64, float64, int64, float64) float64
				purego.RegisterFunc(&call, address)
				got := call(1, 0.5, 2, 1.5, 3, 2.5, 4, 3.5, 5, 4.5, 6, 5.5, 7, 6.5, 8, 7.5, 9, 8.5, 10, 9.5)
				if got != want {
					t.Fatalf("native wide = %g; want %g", got, want)
				}
				runtime.KeepAlive(p)
			})
		})
	}
}
