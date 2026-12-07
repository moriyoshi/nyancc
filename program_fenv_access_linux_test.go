//go:build linux && (amd64 || arm64)

package nyancc

import (
	"encoding/binary"
	"runtime"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestFenvAccessArithmetic(t *testing.T) {
	const source = `
#include <fenv.h>
#include <float.h>
#pragma STDC FENV_ACCESS ON
static const long double static_half = 1.0L + LDBL_EPSILON / 2.0L;

static float narrow_return(double value) { return value; }
static int check_parameter(float value) { return value > 1.0F; }

int rounding(void) {
    fenv_t saved;
    if (fegetenv(&saved) != 0) return 0;
    if (fesetround(FE_UPWARD) != 0) return 0;
    double up = 1.0 + 0x1p-53;
    long double wide_up = 1.0L + LDBL_EPSILON / 2.0L;
    float narrow_up = 1.0 + 0x1p-24;
    float assigned = 0.0F;
    assigned = 1.0 + 0x1p-24;
    int up_ok = up == 1.0 + DBL_EPSILON && wide_up == 1.0L + LDBL_EPSILON
                && narrow_up == 1.0F + FLT_EPSILON && assigned == narrow_up
                && narrow_return(1.0 + 0x1p-24) == narrow_up
                && check_parameter(1.0 + 0x1p-24);
    int down_ok = 0;
    if (fesetround(FE_DOWNWARD) == 0) {
        double down = 1.0 + 0x1p-53;
        long double wide_down = 1.0L + LDBL_EPSILON / 2.0L;
        float narrow_down = 1.0 + 0x1p-24;
        down_ok = down == 1.0 && wide_down == 1.0L && narrow_down == 1.0F && static_half == 1.0L;
    }
    return fesetenv(&saved) == 0 && up_ok && down_ok;
}

int exceptions(void) {
    fenv_t saved;
    if (feholdexcept(&saved) != 0) return 0;
    (void)(1.0 / 3.0);
    int first = fetestexcept(FE_INEXACT) != 0;
    feclearexcept(FE_INEXACT);
    (void)(1.0F / 3.0F);
    int second = fetestexcept(FE_INEXACT) != 0;
    feclearexcept(FE_INEXACT);
    (void)(1.0L / 3.0L);
    int third = fetestexcept(FE_INEXACT) != 0;
    return fesetenv(&saved) == 0 && first && second && third;
}

int compare_nans(double q, double s, long double wide_q, long double wide_s) {
    fenv_t saved;
    if (feholdexcept(&saved) != 0) return 0;
    (void)(q == 1.0);
    (void)(wide_q != 1.0L);
    int valid = fetestexcept(FE_INVALID) == 0;
    (void)(q < 1.0);
    valid = valid && fetestexcept(FE_INVALID) != 0;
    feclearexcept(FE_INVALID);
    (void)(wide_q >= 1.0L);
    valid = valid && fetestexcept(FE_INVALID) != 0;
    feclearexcept(FE_INVALID);
    (void)(s != 1.0);
    valid = valid && fetestexcept(FE_INVALID) != 0;
    feclearexcept(FE_INVALID);
    (void)(bool)wide_s;
    valid = valid && fetestexcept(FE_INVALID) != 0;
    return fesetenv(&saved) == 0 && valid;
}
`
	for _, entry := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(entry.name, func(t *testing.T) {
			program, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, entry.flavor)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := program.Close(); err != nil {
					t.Error(err)
				}
			})
			assertProgramResult(t, program, "rounding", 1)
			assertProgramResult(t, program, "exceptions", 1)
			var quiet, signaling [16]byte
			if runtime.GOARCH == "amd64" {
				binary.LittleEndian.PutUint64(quiet[:], 0xc000000000000001)
				binary.LittleEndian.PutUint64(quiet[8:], 0x7fff)
				binary.LittleEndian.PutUint64(signaling[:], 0x8000000000000001)
				binary.LittleEndian.PutUint64(signaling[8:], 0x7fff)
			} else {
				binary.LittleEndian.PutUint64(quiet[8:], 0x7fff800000000000)
				binary.LittleEndian.PutUint64(signaling[:], 1)
				binary.LittleEndian.PutUint64(signaling[8:], 0x7fff000000000000)
			}
			args := []RecordCallArgument{
				{Word: 0x7ff8000000000001}, {Word: 0x7ff0000000000001},
				{Record: quiet[:]}, {Record: signaling[:]},
			}
			if result, err := program.CallWithRecords("compare_nans", nil, args); err != nil || result != 1 {
				t.Fatalf("compare_nans = %d, %v, want 1", result, err)
			}
		})
	}
}
