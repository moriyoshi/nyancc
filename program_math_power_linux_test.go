//go:build linux && (amd64 || arm64)

package nyancc

import (
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"testing"
)

func TestPowerMathRuntime(t *testing.T) {
	requireJITHost(t)
	const source = `
#include <math.h>
#include <fenv.h>
#include <errno.h>
#include <float.h>
static float snan_f = FLT_SNAN;
static double snan_d = DBL_SNAN;
static long double snan_l = LDBL_SNAN;
#define CHECK(S, T) do { \
 if (pown##S(-1, 9007199254740993LL) != -1 || pown##S(-1, (-9223372036854775807LL-1)) != 1) return 1; \
 if (!signbit(pown##S((T)-0.0, 9007199254740993LL))) return 2; \
 if (!signbit(rootn##S((T)-0.0, 9007199254740993LL))) return 3; \
 if (rootn##S(-8, 3) > (T)-1.9999 || rootn##S(-8, 3) < (T)-2.0001) return 4; \
 if (compoundn##S((T)0.5, 2) < (T)2.2499 || compoundn##S((T)0.5, 2) > (T)2.2501) return 5; \
 if (powr##S(4, (T)0.5) != 2 || rsqrt##S(4) != (T)0.5) return 6; \
 feclearexcept(FE_ALL_EXCEPT); \
 if (!isnan(powr##S((T)NAN, 0)) || !isnan(powr##S(1, (T)NAN)) || fetestexcept(FE_INVALID)) return 17; \
 feclearexcept(FE_ALL_EXCEPT); errno = 0; \
 if (!isnan(rootn##S(-1, 2)) || errno != EDOM || !(fetestexcept(FE_INVALID))) return 7; \
 feclearexcept(FE_ALL_EXCEPT); errno = 0; \
 if (!isinf(pown##S((T)-0.0, -3)) || !signbit(pown##S((T)-0.0, -3)) || errno != ERANGE || !(fetestexcept(FE_DIVBYZERO))) return 8; \
 feclearexcept(FE_ALL_EXCEPT); errno = 0; \
 if (!isnan(powr##S(0, 0)) || errno != EDOM || !(fetestexcept(FE_INVALID))) return 9; \
 feclearexcept(FE_ALL_EXCEPT); errno = 0; \
 if (!isinf(rsqrt##S((T)-0.0)) || !signbit(rsqrt##S((T)-0.0)) || errno != ERANGE || !(fetestexcept(FE_DIVBYZERO))) return 10; \
} while (0)
int entry(void) {
 CHECK(, double); CHECK(f, float); CHECK(l, long double);
 feclearexcept(FE_ALL_EXCEPT);
 volatile float rf = pownf(snan_f, 0);
 if (!(fetestexcept(FE_INVALID)) || !isnan(rf)) return 18;
 feclearexcept(FE_ALL_EXCEPT);
 volatile double rd = pown(snan_d, 0);
 if (!(fetestexcept(FE_INVALID)) || !isnan(rd)) return 19;
 feclearexcept(FE_ALL_EXCEPT);
 volatile long double rl = pownl(snan_l, 0);
 if (!(fetestexcept(FE_INVALID)) || !isnan(rl)) return 20;
 feclearexcept(FE_ALL_EXCEPT);
 if (pown(NAN, 0) != 1 || fetestexcept(FE_INVALID)) return 21;
 if (compoundn(-1.1, 0) == 1 || !isnan(compoundn(-1.1, 0))) return 11;
 if (pownf(0x1.000002p0f, 16777217LL) != (float)powl(0x1.000002p0L, 16777217.0L)) return 14;
 feclearexcept(FE_ALL_EXCEPT); errno = 0;
 if (!isinf(pownf(2, 128)) || errno != ERANGE || !(fetestexcept(FE_OVERFLOW))) return 15;
 feclearexcept(FE_ALL_EXCEPT); errno = 0;
 if (pownf(2, -150) != 0 || errno != ERANGE || !(fetestexcept(FE_UNDERFLOW))) return 16;
 if (compoundn(NAN, 0) != 1 || !isnan(powr(1, INFINITY))) return 12;
 if (pown(2, -1023) == 0 || rootn(0x1p-1074, -2) == INFINITY) return 13;
 return 42;
}
`
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			units := []TranslationUnit{
				{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}},
				{Source: mathPowerImplementation, Options: SourceOptions{IncludeFS: StandardHeaders()}},
			}
			p, err := CompileProgram(units, compile.TargetSpec{}, tc.flavor)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "entry", 42)
		})
	}
}
