package nyancc

import (
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"testing"
)

func TestAtomicHeaderOperations(t *testing.T) {
	requireJITHost(t)
	source := `
#include <stdatomic.h>
static_assert(__STDC_VERSION_STDATOMIC_H__ == 202311L);
static_assert(ATOMIC_INT_LOCK_FREE == 2);
int run(void) {
 atomic_int x = 2;
 atomic_flag flag = ATOMIC_FLAG_INIT;
 int arr[] = {42};
 _Atomic(int *) ptr = arr;
 _Atomic(typeof(nullptr)) null = nullptr;
 if (atomic_load(&ptr)[0] != 42 || atomic_load(&null) != nullptr) return 0;
 atomic_store(&null, nullptr);
 typeof(nullptr) expect_null = nullptr;
 if (atomic_exchange(&null, nullptr) != nullptr || !atomic_compare_exchange_strong(&null, &expect_null, nullptr)) return 0;
 int expected = 5, calls = 0;
 atomic_init(&x, 3);
 atomic_store_explicit(&x, 4, (calls++, memory_order_release));
 if (atomic_fetch_add(&x, 1) != 4) return 0;
 if (!atomic_compare_exchange_strong(&x, &expected, 9)) return 0;
 expected = 3;
 if (atomic_compare_exchange_weak(&x, &expected, 8) || expected != 9) return 0;
 if (!atomic_is_lock_free(&x) || atomic_load(&x) != 9) return 0;
 if (atomic_flag_test_and_set(&flag) || !atomic_flag_test_and_set(&flag)) return 0;
 atomic_flag_clear(&flag);
 atomic_thread_fence(memory_order_seq_cst);
 atomic_signal_fence(memory_order_relaxed);
 return calls == 1 && !atomic_flag_test_and_set(&flag);
}
`
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, flavor)
		if err != nil {
			t.Fatal(err)
		}
		assertProgramResult(t, p, "run", 1)
		p.Close()
	}
}

func TestAddressableAtomicHeaderFunctions(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	const source = `
#include <stdatomic.h>

static bool (*set_flag)(volatile atomic_flag *) = &atomic_flag_test_and_set;
static bool (*set_explicit)(volatile atomic_flag *, memory_order) = &atomic_flag_test_and_set_explicit;
static void (*clear_flag)(volatile atomic_flag *) = &atomic_flag_clear;
static void (*clear_explicit)(volatile atomic_flag *, memory_order) = &atomic_flag_clear_explicit;
static void (*signal_fence)(memory_order) = &atomic_signal_fence;
#undef atomic_thread_fence

extern "Go" int Entry(void) {
    volatile atomic_flag flag = ATOMIC_FLAG_INIT;
    atomic_thread_fence(memory_order_release);
    if (set_flag(&flag) || !(atomic_flag_test_and_set)(&flag)) return 1;
    clear_explicit(&flag, memory_order_release);
    if (set_explicit(&flag, memory_order_acquire)) return 2;
    clear_flag(&flag);
    signal_fence(memory_order_acquire);
    return (atomic_flag_test_and_set)(&flag) ? 3 : 42;
}
`
	unit := TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{unit}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "Entry", 42)
		})
	}
	for _, arch := range []string{"arm64", "amd64"} {
		t.Run("assembly/"+arch, func(t *testing.T) {
			if _, _, err := EmitGoAssembly(unit, compile.TargetSpec{Architecture: arch}, "generated", "Entry"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAtomicBuiltinConstraints(t *testing.T) {
	for _, stmt := range []string{
		`int x; atomic_load(&x);`,
		`atomic_int x; atomic_store(&x, (void *)1);`,
		`const atomic_int x = 0; atomic_store(&x, 1);`,
		`atomic_int x; long expected; atomic_compare_exchange_strong(&x, &expected, 1);`,
		`atomic_int x; atomic_load_explicit(&x, (void *)0);`,
		`_Atomic(float) x; atomic_fetch_add(&x, 1);`,
		`atomic_bool x; atomic_fetch_add(&x, 1);`,
	} {
		unit := TranslationUnit{Source: "#include <stdatomic.h>\nvoid f(void) { " + stmt + " }\n", Options: SourceOptions{IncludeFS: StandardHeaders()}}
		if _, err := translateIntUnit(unit); err == nil {
			t.Errorf("%s: expected diagnostic", stmt)
		}
	}
}
