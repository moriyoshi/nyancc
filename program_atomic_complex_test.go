package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestAtomicComplexOperations(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	source := `#include <stdatomic.h>
#include <complex.h>
#define TEST(T, MAKE) do { \
 _Atomic(T _Complex) x; T _Complex expected = MAKE(9, 8); \
 atomic_init(&x, MAKE(1, 2)); \
 x += MAKE(2, 3); \
 if (atomic_load(&x) != MAKE(3, 5)) return 1; \
 if (atomic_compare_exchange_strong(&x, &expected, MAKE(6, 7))) return 2; \
 if (expected != MAKE(3, 5)) return 3; \
 if (!atomic_compare_exchange_strong(&x, &expected, MAKE(6, 7))) return 4; \
 if (atomic_exchange(&x, MAKE(8, 9)) != MAKE(6, 7)) return 5; \
 if (atomic_load(&x) != MAKE(8, 9)) return 6; \
} while (0)
int entry(void) {
 TEST(float, CMPLXF);
 TEST(double, CMPLX);
 TEST(long double, CMPLXL);
 return 42;
}
`
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, flavor)
		if err != nil {
			t.Fatal(err)
		}
		assertProgramResult(t, p, "entry", 42)
		p.Close()
	}
}
