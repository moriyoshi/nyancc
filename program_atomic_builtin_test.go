package nyancc

import (
	"fmt"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestAtomicBuiltinsNative(t *testing.T) {
	requireJITHost(t)
	var source strings.Builder
	source.WriteString(`#include <stdatomic.h>
int pointer_ops(void) {
  int a[5]; _Atomic(int *) p = a;
  int *old = atomic_fetch_add(&p, 2);
  if (old != a || atomic_load(&p) != a + 2) return 0;
  old = atomic_fetch_sub(&p, 1);
  return old == a + 2 && atomic_load(&p) == a + 1;
}
int bitint_ops(void) {
  _Atomic(unsigned _BitInt(5)) x = 31;
  if (atomic_fetch_add(&x, 1) != 31 || atomic_load(&x) != 0) return 0;
  unsigned _BitInt(5) expected = 0;
  if (!atomic_compare_exchange_strong(&x, &expected, 17)) return 0;
  if (atomic_fetch_sub(&x, 18) != 17 || atomic_load(&x) != 31) return 0;
  expected = 31;
  return atomic_compare_exchange_strong(&x, &expected, 5);
}
int flags(void) {
  atomic_flag f = ATOMIC_FLAG_INIT;
  if (atomic_flag_test_and_set(&f)) return 0;
  if (!atomic_flag_test_and_set_explicit(&f, memory_order_relaxed)) return 0;
  atomic_flag_clear(&f);
  atomic_thread_fence(memory_order_acquire);
  atomic_signal_fence(memory_order_seq_cst);
  return !atomic_flag_test_and_set(&f);
}
`)
	for i, typ := range []string{"unsigned char", "unsigned short", "unsigned int", "unsigned long"} {
		fmt.Fprintf(&source, `
int width_%d(void) {
  _Atomic(%s) x = 3;
  %s expected = 2;
  if (atomic_compare_exchange_strong(&x, &expected, 9) || expected != 3) return 0;
  if (!atomic_compare_exchange_weak_explicit(&x, &expected, 9, memory_order_relaxed, memory_order_relaxed) || expected != 3) return 0;
  if (atomic_exchange(&x, 7) != 9) return 0;
  if (atomic_fetch_add(&x, 3) != 7) return 0;
  if (atomic_fetch_sub(&x, 2) != 10) return 0;
  if (atomic_fetch_or(&x, 3) != 8) return 0;
  if (atomic_fetch_xor(&x, 1) != 11) return 0;
  if (atomic_fetch_and(&x, 6) != 10) return 0;
  atomic_store_explicit(&x, 13, memory_order_release);
  return atomic_load_explicit(&x, memory_order_acquire) == 13 && atomic_is_lock_free(&x);
}
`, i, typ, typ)
	}
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{{Source: source.String(), Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, tc.flavor)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			for _, name := range []string{"pointer_ops", "flags", "bitint_ops", "width_0", "width_1", "width_2", "width_3"} {
				assertProgramResult(t, p, name, 1)
			}
		})
	}
}
