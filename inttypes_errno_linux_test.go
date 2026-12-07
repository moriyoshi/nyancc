//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestInttypesErrnoHeaders(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	libc, err := purego.Dlopen("libc.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Skipf("GNU libc unavailable: %v", err)
	}
	defer purego.Dlclose(libc)
	symbols := make(map[string]uintptr)
	for _, name := range []string{"__errno_location", "snprintf", "sscanf", "imaxabs", "imaxdiv", "strtoimax", "strtoumax", "wcstoimax", "wcstoumax"} {
		symbols[name], err = purego.Dlsym(libc, name)
		if err != nil {
			t.Fatal(err)
		}
	}
	source := `
#include <inttypes.h>
#include <errno.h>
#include <stdio.h>
static_assert(__STDC_VERSION_INTTYPES_H__ == 202311L);
static_assert(sizeof(imaxdiv_t) == 16);
static_assert(sizeof(PRIbFAST16) == 3 && sizeof(SCNbPTR) == 3);
int entry(void) {
 char out[80];
 int8_t a = -12; uint_fast16_t b = 4294967297UL; int64_t c = 12345678901L;
 if (snprintf(out, sizeof out, "%" PRId8 " %" PRIuFAST16 " %" PRId64, a, b, c) < 0) return 1;
 int8_t aa = 0; uint_fast16_t bb = 0; int64_t cc = 0;
 if (sscanf(out, "%" SCNd8 " %" SCNuFAST16 " %" SCNd64, &aa, &bb, &cc) != 3) return 2;
 if (aa != a || bb != b || cc != c) return 3;
 if (imaxabs(-9) != 9) return 4;
 imaxdiv_t d = imaxdiv(-43, 5);
 if (d.quot != -8 || d.rem != -3) return 5;
 char *end; errno = 0;
 if (strtoimax("9223372036854775808", &end, 10) != INTMAX_MAX || errno != ERANGE || *end) return 6;
 if (strtoumax("123x", &end, 10) != 123 || *end != 'x') return 7;
 wchar_t wide[] = { '4', '2', 0 }; wchar_t *wend;
 if (wcstoimax(wide, &wend, 10) != 42 || *wend) return 8;
 if (wcstoumax(wide, &wend, 10) != 42 || *wend) return 9;
 errno = EDOM; if (*(&errno) != EDOM) return 10;
 return 42;
}
`
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, flavor, NativeSymbols{Functions: symbols})
		if err != nil {
			t.Fatal(err)
		}
		assertProgramResult(t, p, "entry", 42)
		p.Close()
	}
}
