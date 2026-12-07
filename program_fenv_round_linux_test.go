//go:build linux && (amd64 || arm64)

package nyancc

import (
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestFenvRoundProgram(t *testing.T) {
	const source = `
#include <fenv.h>
#include <float.h>
#include <complex.h>
#include <stdatomic.h>
#pragma STDC FENV_ACCESS ON
#pragma STDC FENV_ROUND FE_UPWARD
static double static_up = 1.0 + 0x1p-53;
static float static_cast = 1.0 + 0x1p-24;
static float tiny_literal = 1e-999999F;
static double double_literal = 0x1.00000000000008p0;
static double complex mixed_zero = CMPLX(1.0, -0.0) + 1.0;
#if LDBL_MANT_DIG == 64
static long double wide_literal = 0x1.0000000000000001p0L;
#else
static long double wide_literal = 0x1.00000000000000000000000000008p0L;
#endif
constexpr double constexpr_up = 1.0 + 0x1p-53;

static double go_up(double x) { return x + 0x1p-53; }
static long double go_wide_up(long double x) { return x + LDBL_EPSILON / 2.0L; }

#pragma STDC FENV_ROUND FE_DOWNWARD
static double static_down = 1.0 + 0x1p-53;
static double static_zero = 1.0 - 1.0;
double negative_zero(void) { return static_zero; }
double negative_imaginary_zero(void) { return cimag(mixed_zero); }
static double go_down(double x) { return x + 0x1p-53; }

#pragma STDC FENV_ROUND FE_DYNAMIC
int verify(void) {
    fenv_t saved;
    if (feholdexcept(&saved) != 0) return 0;
    int ok = 0;
    if (fesetround(FE_DOWNWARD) == 0) {
        double ambient = 1.0 + 0x1p-53;
        double up = go_up(1.0);
        long double wide = go_wide_up(1.0L);
        double scope = 0.0, nested = 0.0, after = 0.0;
        _Atomic(float) atomic_value = 0;
        {
            #pragma STDC FENV_ROUND FE_UPWARD
            scope = 1.0 + 0x1p-53;
            atomic_store(&atomic_value, 1.0 + 0x1p-24);
            {
                #pragma STDC FENV_ROUND FE_DYNAMIC
                nested = 1.0 + 0x1p-53;
            }
            after = 1.0 + 0x1p-53;
        }
        ok = ambient == 1.0 && nested == 1.0 && fegetround() == FE_DOWNWARD
             && up == 1.0 + DBL_EPSILON && scope == up && after == up
             && wide == 1.0L + LDBL_EPSILON && wide_literal == wide
             && static_up == up && constexpr_up == up && double_literal == up
             && static_down == 1.0 && static_cast == 1.0F + FLT_EPSILON && atomic_value == static_cast
             && tiny_literal == FLT_TRUE_MIN && fetestexcept(FE_INEXACT) != 0;
    }
    if (fesetround(FE_UPWARD) == 0) {
        double down = go_down(1.0);
        ok = ok && down == 1.0 && fegetround() == FE_UPWARD;
    } else {
        ok = 0;
    }
    return fesetenv(&saved) == 0 && ok;
}
`
	for _, entry := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(entry.name, func(t *testing.T) {
			program, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, entry.abi)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := program.Close(); err != nil {
					t.Error(err)
				}
			})
			assertProgramResult(t, program, "verify", 1)
			for _, name := range []string{"negative_zero", "negative_imaginary_zero"} {
				if bits, err := program.Call(name); err != nil || bits != 1<<63 {
					t.Fatalf("%s bits = %#x, %v, want negative zero", name, bits, err)
				}
			}
		})
	}
}

func TestFenvRoundLibraryCalls(t *testing.T) {
	lib, err := purego.Dlopen("libc.so.6", purego.RTLD_LOCAL|purego.RTLD_NOW)
	if err != nil {
		t.Fatal(err)
	}
	defer purego.Dlclose(lib)
	natives := NativeSymbols{Functions: make(map[string]uintptr)}
	for _, name := range []string{"strtod", "snprintf"} {
		address, err := purego.Dlsym(lib, name)
		if err != nil {
			t.Fatal(err)
		}
		natives.Functions[name] = address
	}
	const source = `
#include <fenv.h>
#include <stdio.h>
#include <stdlib.h>
#pragma STDC FENV_ACCESS ON
#pragma STDC FENV_ROUND FE_UPWARD
int verify(void) {
    fenv_t saved;
    if (feholdexcept(&saved) != 0) return 0;
    int ok = 0;
    if (fesetround(FE_DOWNWARD) == 0) {
        double direct = strtod("0x1.00000000000008p0", 0);
        double suppressed = (strtod)("0x1.00000000000008p0", 0);
        double (*indirect)(const char *, char **) = &strtod;
        double through_pointer = indirect("0x1.00000000000008p0", 0);
        char rounded[16], dynamic[16];
        int n = snprintf(rounded, sizeof(rounded), "%.0f%.0f%.0f%.0f%.0f%.0f", 0.5, 0.5, 0.5, 0.5, 0.5, 0.5);
        int m = (snprintf)(dynamic, sizeof(dynamic), "%.0f%.0f%.0f%.0f%.0f%.0f", 0.5, 0.5, 0.5, 0.5, 0.5, 0.5);
        ok = direct == 0x1.0000000000001p0 && suppressed == 1.0 && through_pointer == 1.0
             && n == 6 && m == 6 && rounded[0] == '1' && rounded[5] == '1' && dynamic[0] == '0' && dynamic[5] == '0'
             && fegetround() == FE_DOWNWARD;
    }
    return fesetenv(&saved) == 0 && ok;
}
`
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		program, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, flavor, natives)
		if err != nil {
			t.Fatal(err)
		}
		assertProgramResult(t, program, "verify", 1)
		if err := program.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
