package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestAtomicWideBuiltinsNative(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	source := `#include <stdatomic.h>
struct pair { long a, b; };
int run(void) {
    _Atomic(struct pair) x;
    struct pair a = {1, 2}, b = {3, 4}, expected = {0, 0}, got;
    atomic_init(&x, a);
    got = atomic_load_explicit(&x, memory_order_relaxed);
    if (got.a != 1 || got.b != 2) return 0;
    atomic_store(&x, b);
    got = atomic_exchange(&x, a);
    if (got.a != 3 || got.b != 4) return 0;
    if (atomic_compare_exchange_strong(&x, &expected, b)) return 0;
    if (expected.a != 1 || expected.b != 2) return 0;
    if (!atomic_compare_exchange_weak_explicit(&x, &expected, b, memory_order_acq_rel, memory_order_acquire)) return 0;
    got = atomic_load(&x);
    if (got.a != 3 || got.b != 4) return 0;
    return 1;
}
int wide_float(void) {
    _Atomic(long double) x;
    long double expected = 2.0L;
    atomic_init(&x, 1.0L);
    if (atomic_compare_exchange_strong(&x, &expected, 3.0L) || expected != 1.0L) return 0;
    if (!atomic_compare_exchange_strong(&x, &expected, 3.0L)) return 0;
    if (atomic_exchange(&x, 4.0L) != 3.0L) return 0;
    atomic_store(&x, 5.0L);
    return atomic_load(&x) == 5.0L;
}
int evaluation(void) {
    _Atomic(struct pair) x;
    struct pair a = {1, 2};
    int i = 0;
    _Atomic(struct pair) *p[1] = {&x};
    atomic_init(p[i++], a);
    if (i != 1) return 0;
    (void)atomic_is_lock_free(p[i++ - 1]);
    return i == 2;
}
int const_member(void) {
    struct item { const long n; } a = {1}, b = {2}, expected = {1};
    _Atomic(struct item) x;
    atomic_init(&x, a);
    if (!atomic_compare_exchange_strong(&x, &expected, b)) return 0;
    return atomic_load(&x).n == 2 && expected.n == 1;
}
`
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, flavor)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"run", "wide_float", "evaluation", "const_member"} {
			assertProgramResult(t, p, name, 1)
		}
		p.Close()
	}
}
