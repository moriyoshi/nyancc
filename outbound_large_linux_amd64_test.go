package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestLargeAMD64OutboundMixedRegisters(t *testing.T) {
	requireJITHost(t)
	const source = `
#include <complex.h>
#include <stdarg.h>
struct Big { alignas(64) char bytes[32768]; };
struct Pair { long integer; double fraction; };

static struct Pair mixed(struct Big b, long a, long c, long d, long e, long f, long g,
                         long spilled, double x, double y) {
    struct Pair r = {b.bytes[0] + b.bytes[32767] + a + c + d + e + f + g + spilled, x + y};
    return r;
}
static double variadic(int marker, ...) {
    va_list ap;
    va_start(ap);
    double a = va_arg(ap, double);
    struct Big b = va_arg(ap, struct Big);
    double c = va_arg(ap, double);
    long tail = va_arg(ap, long);
    va_end(ap);
    return marker + a + b.bytes[0] + b.bytes[32767] + c + tail;
}
static long double scalar_x87(struct Big b) { return b.bytes[32767] + 0.25L; }
static long double _Complex pair_x87(struct Big b) {
    return CMPLXL(b.bytes[0] + 0.5L, b.bytes[32767] + 0.25L);
}
int entry(void) {
    struct Big b = { .bytes = { [0] = 11, [32767] = 23 } };
    struct Pair r = mixed(b, 1, 2, 3, 4, 5, 6, 7, 0.5, 0.75);
    if (r.integer != 62 || r.fraction != 1.25) return 1;
    if (variadic(5, 0.5, b, 0.75, 7L) != 47.25) return 2;
    if (scalar_x87(b) != 23.25L || pair_x87(b) != CMPLXL(11.5L, 23.25L)) return 3;
    return 42;
}
`
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		program, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, flavor)
		if err != nil {
			t.Fatalf("%v: %v", flavor, err)
		}
		assertProgramResult(t, program, "entry", 42)
		program.Close()
	}
}
