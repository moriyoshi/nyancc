package nyancc

import (
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func compileAtomicOrderSource(body string) (*Program, error) {
	src := "#include <stdatomic.h>\n_Atomic int x;\nint f(int o) {\n" + body + "\nreturn 1;\n}\n"
	return CompileProgram([]TranslationUnit{{Source: src, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, abi.C)
}

func TestAtomicInvalidMemoryOrders(t *testing.T) {
	requireJITHost(t)
	bad := []string{
		"atomic_load_explicit(&x, memory_order_release);",
		"atomic_load_explicit(&x, memory_order_acq_rel);",
		"atomic_store_explicit(&x, 1, memory_order_acquire);",
		"atomic_store_explicit(&x, 1, memory_order_consume);",
		"atomic_store_explicit(&x, 1, memory_order_acq_rel);",
		"int e = 0; atomic_compare_exchange_strong_explicit(&x, &e, 1, memory_order_seq_cst, memory_order_release);",
		"int e = 0; atomic_compare_exchange_weak_explicit(&x, &e, 1, memory_order_seq_cst, memory_order_acq_rel);",
		"atomic_fetch_add_explicit(&x, 1, 6);",
		"atomic_fetch_add_explicit(&x, 1, -1);",
		"atomic_thread_fence(7);",
		"atomic_flag_clear_explicit(&(atomic_flag){0}, memory_order_acquire);",
	}
	for _, body := range bad {
		p, err := compileAtomicOrderSource(body)
		if err == nil {
			p.Close()
			t.Errorf("%s: expected a diagnostic", body)
		} else if !strings.Contains(err.Error(), "memory order") {
			t.Errorf("%s: unexpected error %v", body, err)
		}
	}
}

func TestAtomicValidAndDynamicMemoryOrders(t *testing.T) {
	requireJITHost(t)
	p, err := compileAtomicOrderSource(`int e = 0; atomic_flag fl = ATOMIC_FLAG_INIT;
  atomic_load_explicit(&x, memory_order_consume);
  atomic_load_explicit(&x, memory_order_relaxed);
  atomic_store_explicit(&x, 1, memory_order_release);
  atomic_compare_exchange_strong_explicit(&x, &e, 1, memory_order_acq_rel, memory_order_acquire);
  atomic_compare_exchange_weak_explicit(&x, &e, 1, memory_order_release, memory_order_relaxed);
  atomic_thread_fence(memory_order_relaxed); atomic_signal_fence(memory_order_acq_rel);
  atomic_flag_test_and_set_explicit(&fl, memory_order_acquire);
  atomic_flag_clear_explicit(&fl, memory_order_release);
  atomic_load_explicit(&x, o); atomic_store_explicit(&x, 2, o);
  atomic_fetch_add_explicit(&x, 1, o); atomic_thread_fence(o);
  atomic_compare_exchange_strong_explicit(&x, &e, 1, o, o);`)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	assertProgramResult(t, p, "f", 1, 5)
}
