//go:build linux && (amd64 || arm64)

package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func TestC23MinMaxFallback(t *testing.T) {
	requireJITHost(t)
	const source = `
#include <math.h>
#include <fenv.h>
#define CHECK(T, S) do { \
    T p = (T)0, n = -(T)0, q = (T)NAN; \
    if (signbit(fmaximum##S(n,p)) || !signbit(fminimum##S(p,n))) return 1; \
    if (signbit(fmaximum_mag##S(n,p)) || !signbit(fminimum_mag##S(p,n))) return 2; \
    if (fmaximum_mag##S(-4,4) != 4 || fminimum_mag##S(4,-4) != -4) return 3; \
    if (fmaximum_mag_num##S(-5,2) != -5 || fminimum_mag_num##S(-5,2) != 2) return 4; \
    if (!isnan(fmaximum##S(q,2)) || !isnan(fminimum_mag##S(2,q))) return 5; \
    if (fmaximum_num##S(q,2) != 2 || fminimum_num##S(2,q) != 2) return 6; \
    if (!isnan(fmaximum_mag_num##S(q,q))) return 7; \
} while (0)
int entry(void) {
    CHECK(float, f); CHECK(double, ); CHECK(long double, l);
    feclearexcept(FE_ALL_EXCEPT);
    if (fmaximum_num(NAN, 3) != 3 || fetestexcept(FE_INVALID)) return 10;
    union { unsigned long u; double d; } sn;
    sn.u = 0x7ff0000000000001UL;
    feclearexcept(FE_ALL_EXCEPT);
    if (fmaximum_num(sn.d, 3) != 3 || !(fetestexcept(FE_INVALID))) return 8;
    feclearexcept(FE_ALL_EXCEPT);
    if (!isnan(fminimum(sn.d, 3)) || !(fetestexcept(FE_INVALID))) return 9;
    return 42;
}`
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			opts := SourceOptions{IncludeFS: StandardHeaders()}
			p, err := CompileProgram([]TranslationUnit{{Source: mathMinMaxImplementation + "\n" + source + "\n", Options: opts}}, compile.TargetSpec{}, tc.flavor)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "entry", 42)
		})
	}
}

func TestC23MinMaxFallbackSelection(t *testing.T) {
	const source = "double fmaximum(double, double); double fminimum(double, double);\n"
	for _, arch := range []string{"amd64", "arm64"} {
		unit, err := translateIntUnitForTarget(TranslationUnit{Source: source}, arch)
		if err != nil {
			t.Fatal(err)
		}
		units, err := appendStandardLibrary([]*frontend.IntTranslationUnit{unit}, NativeSymbols{Functions: map[string]uintptr{"fmaximum": 1}}, arch, false)
		if err != nil || len(units) != 2 {
			t.Fatalf("%s: fallback units=%d, err=%v", arch, len(units), err)
		}
		foundMax, foundMin := false, false
		for _, fn := range units[1].Declarations {
			if fn.Name == "fmaximum" {
				foundMax = fn.Definition == nil
			}
			if fn.Name == "fminimum" {
				foundMin = fn.Definition != nil
			}
		}
		if !foundMax || !foundMin {
			t.Fatalf("%s: missing override or fallback", arch)
		}
		units, err = appendStandardLibrary([]*frontend.IntTranslationUnit{unit}, NativeSymbols{Functions: map[string]uintptr{"fmaximum": 1, "fminimum": 2}}, arch, false)
		if err != nil || len(units) != 1 {
			t.Fatalf("%s: unnecessary fallback units=%d, err=%v", arch, len(units), err)
		}
	}
}
