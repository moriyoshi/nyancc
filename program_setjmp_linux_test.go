//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestProgramSetjmp(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	const source = `
#include <setjmp.h>
#include <stdarg.h>
#include <stdint.h>
#include <fenv.h>
static jmp_buf first, second;
static int observed;
void jump_across(jmp_buf);

static void jump_indirect(jmp_buf env, int value) {
    void (*jump)(jmp_buf, int) = longjmp;
    jump(env, value);
}
static void middle(jmp_buf env, int value) { jump_indirect(env, value); }

int direct_and_zero(void) {
    observed = 0;
    if (setjmp(first) == 0) {
        observed = 41;
        middle(first, 0);
        return -1;
    }
    return observed + 1;
}
int exact_value(void) {
    if (setjmp(first) == 37) return 42;
    middle(first, 37);
    return -1;
}
int loop_condition(void) {
    observed = 0;
    while (setjmp(first) == 0) {
        ++observed;
        middle(first, 9);
    }
    return observed + 41;
}
int switch_condition(void) {
    switch (setjmp(first)) {
    case 0:
        middle(first, 42);
        return -1;
    case 42:
        return 42;
    default:
        return -1;
    }
}
int void_statement(void) {
    observed = 0;
    (void)setjmp(first);
    if (observed == 0) {
        observed = 42;
        middle(first, 8);
    }
    return observed;
}
int two_environments(void) {
    observed = 0;
    if (setjmp(first)) return observed + 2;
    if (!setjmp(second)) middle(second, 7);
    observed = 40;
    middle(first, 3);
    return -1;
}
int repeated_resume(void) {
    static int count;
    count = 0;
    if (setjmp(first) != 0) count++;
    if (count < 3) middle(first, 1);
    return count + 39;
}
int preserved_state(int input) {
    volatile int changed = 1;
    int unchanged = input;
    volatile int *address = &changed;
    if (setjmp(first) == 0) {
        *address = 40;
        middle(first, 2);
    }
    return changed + unchanged;
}
int stack_recovery(int length) {
    int (*row)[length] = 0;
    alignas(64) volatile int aligned = 40;
    if (setjmp(first) == 0) {
        aligned = 41;
        middle(first, 5);
    }
    return aligned + (sizeof(*row) == (unsigned long)length * sizeof(int)) +
           ((uintptr_t)&aligned % 64 != 0);
}
static int variadic_resume(int marker, ...) {
    va_list ap;
    va_start(ap, marker);
    if (setjmp(first) == 0) middle(first, 9);
    int result = va_arg(ap, int);
    va_end(ap);
    return marker + result;
}
int variadic_entry(void) { return variadic_resume(2, 40); }
static int variadic_after_resume(int marker, ...) {
    if (setjmp(first) == 0) middle(first, 1);
    va_list ap;
    va_start(ap, marker);
    int result = marker + va_arg(ap, int) + va_arg(ap, int);
    va_end(ap);
    return result;
}
int variadic_late_entry(void) { return variadic_after_resume(2, 17, 23); }
int cross_unit_entry(void) {
    if (setjmp(first) == 0) jump_across(first);
    return 42;
}
int leaf_entry(void) {
    if (setjmp(first) == 0) longjmp(first, 42);
    return 42;
}
struct large_result { long a, b, c; };
static struct large_result return_after_resume(void) {
    if (setjmp(first) == 0) middle(first, 1);
    struct large_result result = { 10, 12, 20 };
    return result;
}
int decl_initializer(void) {
    int r = setjmp(first);
    if (r == 0) middle(first, 42);
    return r;
}
int decl_reruns_following_code(void) {
    static int count;
    count = 0;
    int r = setjmp(first);
    count++;
    if (count < 3) middle(first, count);
    return count * 13 + r + 1;
}
// Locals modified between the setjmp and the longjmp keep their last values,
// volatile or not: nyancc keeps every local of such a function in memory.
int decl_modified_locals(void) {
    int plain = 0;
    long wide = 0;
    volatile int marked = 0;
    int array[2] = {0, 0};
    int r = setjmp(first);
    if (r == 0) {
        plain = 30;
        wide = 8;
        marked = 2;
        array[1] = 1;
        middle(first, 1);
    }
    return plain + (int)wide + marked + array[1] + r;
}
int decl_types(void) {
    int ok = 0;
    long l = setjmp(first);
    if (l == 0) middle(first, -5);
    ok += l == -5;
    unsigned char c = setjmp(first);
    if (c == 0) middle(first, 300);
    ok += c == 44;
    _Bool b = setjmp(first);
    if (!b) middle(first, 256);
    ok += b == 1;
    short s = setjmp(first);
    if (s == 0) middle(first, 70000);
    ok += s == 4464;
    unsigned long u = setjmp(first);
    if (u == 0) middle(first, -1);
    ok += u == ~0ul;
    const int k = setjmp(first);
    if (k == 0) middle(first, 7);
    ok += k == 7;
    volatile int v = setjmp(first);
    if (v == 0) middle(first, 9);
    ok += v == 9;
    return 35 + ok;
}
int decl_in_loop(void) {
    int total = 0;
    for (int i = 0; i < 3; i++) {
        volatile int n = 0;
        int r = setjmp(first);
        n++;
        total += r;
        if (r < 3) middle(first, r + 1);
        total += n;
    }
    return total + 12;
}
int decl_vla_after(int n) {
    int r = setjmp(first);
    int a[n];
    for (int i = 0; i < n; i++) a[i] = i * r;
    if (r < 2) middle(first, r + 1);
    int sum = 0;
    for (int i = 0; i < n; i++) sum += a[i];
    return sum + r + 34;
}
int decl_vla_before(int n) {
    int a[n];
    a[0] = 40;
    int r = setjmp(first);
    if (r == 0) {
        a[0] = 41;
        middle(first, 1);
    }
    return a[0] + r;
}
static int recursive(int depth) {
    if (depth == 0) return 0;
    jmp_buf local;
    int r = setjmp(local);
    if (r == 0) middle(local, depth);
    return r + recursive(depth - 1);
}
int decl_recursive(void) { return recursive(8) + 6; }
int assign_statement(void) {
    int r;
    r = setjmp(first);
    if (r == 0) middle(first, 41);
    return r + 1;
}
static long global_value;
static unsigned char global_small;
int assign_global(void) {
    global_value = setjmp(first);
    if (global_value == 0) middle(first, -9);
    global_small = setjmp(first);
    if (global_small == 0) middle(first, 258);
    return (int)(global_value + 11) + global_small + 40 - 2;
}
int assign_modified_locals(void) {
    int plain = 1, r = 0;
    r = setjmp(first);
    if (r == 0) {
        plain = 41;
        middle(first, 1);
    }
    return plain + r;
}
int assign_in_loop(void) {
    int r = 0, total = 0;
    for (int i = 0; i < 2; i++) {
        r = setjmp(first);
        total += 10;
        if (r == 0) middle(first, 1);
    }
    return total + 2;
}
int void_cast_modified(void) {
    int plain = 0;
    (void)setjmp(first);
    if (plain == 0) {
        plain = 42;
        middle(first, 1);
    }
    return plain;
}
int record_entry(void) {
    struct large_result value = return_after_resume();
    return value.a + value.b + value.c;
}
static fenv_t saved_fenv;
int fenv_entry(void) {
    if (fegetenv(&saved_fenv)) return -1;
    if (fesetround(FE_TONEAREST)) return -2;
    if (setjmp(first) == 0) {
        if (fesetround(FE_DOWNWARD)) { fesetenv(&saved_fenv); return -3; }
        middle(first, 1);
    }
    int result = fegetround() == FE_DOWNWARD ? 42 : -4;
    if (fesetenv(&saved_fenv)) return -5;
    return result;
}

`
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{
				{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}},
				{Source: "#include <setjmp.h>\nvoid jump_across(jmp_buf env) { longjmp(env, 8); }\n", Options: SourceOptions{IncludeFS: StandardHeaders()}},
			}, compile.TargetSpec{}, tc.flavor)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			for _, name := range []string{
				"direct_and_zero", "exact_value", "loop_condition", "switch_condition", "void_statement",
				"two_environments", "repeated_resume", "variadic_entry", "variadic_late_entry",
				"cross_unit_entry", "leaf_entry", "record_entry", "fenv_entry",
				"decl_initializer", "decl_reruns_following_code", "decl_modified_locals", "decl_types", "decl_in_loop",
				"decl_recursive", "assign_statement", "assign_global", "assign_modified_locals", "assign_in_loop",
				"void_cast_modified",
			} {
				t.Run(name, func(t *testing.T) { assertProgramResult(t, p, name, 42) })
			}
			assertProgramResult(t, p, "preserved_state", 42, 2)
			assertProgramResult(t, p, "decl_vla_after", 42, 3)
			assertProgramResult(t, p, "decl_vla_before", 42, 4)
			for _, length := range []uintptr{1, 17, 256} {
				assertProgramResult(t, p, "stack_recovery", 42, length)
			}
		})
	}
}
