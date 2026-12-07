//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

// setjmpBuiltinSource exercises the built-in setjmp family through the JIT
// with both entry conventions. Every function returns 42 on success.
const setjmpBuiltinSource = `
#include <setjmp.h>
#include <stdlib.h>
#include <threads.h>
#include <limits.h>

long __nyancc_syscall(long, long, long, long, long, long);
#if defined(__NYANCC_LONG_DOUBLE_BINARY128__)
#define SYS_RT_SIGPROCMASK 135
#else
#define SYS_RT_SIGPROCMASK 14
#endif
static unsigned long current_mask(void) {
    unsigned long mask = 0;
    __nyancc_syscall(SYS_RT_SIGPROCMASK, 0, 0, (long)&mask, 8, 0);
    return mask;
}
static void block_signal(int number) {
    unsigned long bit = 1UL << (number - 1);
    __nyancc_syscall(SYS_RT_SIGPROCMASK, 0, (long)&bit, 0, 8, 0);
}
static void unblock_signal(int number) {
    unsigned long bit = 1UL << (number - 1);
    __nyancc_syscall(SYS_RT_SIGPROCMASK, 1, (long)&bit, 0, 8, 0);
}

static jmp_buf env;

static void jump(int value) { longjmp(env, value); }

int jump_values(void) {
    int ok = 0;
    int r = setjmp(env);
    if (r == 0) jump(0);
    ok += r == 1;
    r = setjmp(env);
    if (r == 0) jump(1);
    ok += r == 1;
    r = setjmp(env);
    if (r == 0) jump(-5);
    ok += r == -5;
    r = setjmp(env);
    if (r == 0) jump(INT_MIN);
    ok += r == INT_MIN;
    r = setjmp(env);
    if (r == 0) jump(INT_MAX);
    ok += r == INT_MAX;
    return ok + 37;
}

int underscore_names(void) {
    int r = _setjmp(env);
    if (r == 0) _longjmp(env, 0);
    return r + 41;
}

static int depth_reached;
static void descend(int depth, int limit) {
    volatile char padding[64];
    padding[0] = (char)depth;
    depth_reached = depth;
    if (depth == limit) jump(depth);
    descend(depth + 1, limit);
    padding[1] = 1;
}
int deep_frames(int limit) {
    int r = setjmp(env);
    if (r == 0) descend(1, limit);
    return r == limit && depth_reached == limit ? 42 : -1;
}

static int through_recursion(int n) {
    jmp_buf local;
    if (n == 0) return 0;
    int r = setjmp(local);
    if (r == 0) longjmp(local, n);
    return r + through_recursion(n - 1);
}
int nested_recursion(void) { return through_recursion(8) + 6; }

int loop_counts(void) {
    volatile int count = 0;
    int r = setjmp(env);
    if (r < 10) {
        count++;
        jump(r + 1);
    }
    return count + 32;
}

static int vla_jump(int n) {
    int r = setjmp(env);
    int values[n];
    for (int i = 0; i < n; i++) values[i] = i * (r + 1);
    if (r == 0) jump(1);
    int sum = 0;
    for (int i = 0; i < n; i++) sum += values[i];
    return sum;
}
int vla_frames(void) { return vla_jump(5) == 20 && vla_jump(1) == 0 ? 42 : -1; }

static void big_frame(int value) {
    volatile int big[20000];
    big[0] = 1;
    big[19999] = value;
    jump(big[19999] + big[0]);
}
int large_frames(void) {
    int r = setjmp(env);
    if (r == 0) big_frame(40);
    return r + 1;
}

static int compare_and_jump(const void *a, const void *b) {
    longjmp(env, 30);
    return 0;
}
int through_native_frames(void) {
    int values[4] = {4, 3, 2, 1};
    int r = setjmp(env);
    if (r == 0) qsort(values, 4, sizeof values[0], compare_and_jump);
    return r + 12;
}

struct holder { int before; jmp_buf buffer; int after; };
int buffer_in_structure(void) {
    struct holder h = { 1, {{{0}}}, 2 };
    int r = setjmp(h.buffer);
    if (r == 0) longjmp(h.buffer, 39);
    return r + h.before + h.after;
}

int signal_mask(void) {
    sigjmp_buf saved;
    int ok = 0;
    unblock_signal(10);
    if (sigsetjmp(saved, 1) == 0) {
        block_signal(10);
        siglongjmp(saved, 1);
    }
    ok += !(current_mask() & (1UL << 9));
    if (sigsetjmp(saved, 0) == 0) {
        block_signal(10);
        siglongjmp(saved, 1);
    }
    ok += !!(current_mask() & (1UL << 9));
    unblock_signal(10);
    if (sigsetjmp(saved, 1) == 0) {
        block_signal(10);
        longjmp(saved, 1); /* longjmp restores a saved mask too, as glibc's */
    }
    ok += !(current_mask() & (1UL << 9));
    return ok + 39;
}

static int thread_body(void *arg) {
    jmp_buf local;
    int total = 0;
    for (int i = 1; i <= 50; i++) {
        int r = setjmp(local);
        if (r == 0) longjmp(local, i);
        total += r;
    }
    return total == 1275 ? 1 : 0;
}
int threads(void) {
    thrd_t id[4];
    int ok = 0, status;
    for (int i = 0; i < 4; i++) thrd_create(&id[i], thread_body, 0);
    for (int i = 0; i < 4; i++) {
        thrd_join(id[i], &status);
        ok += status;
    }
    return ok == 4 ? 42 : -1;
}

/* Bailing cases: each must stop the process. */
static jmp_buf zeroed;
static jmp_buf *saved_buffer;
static void remember(void) {
    jmp_buf local;
    saved_buffer = &local;
    if (setjmp(local) == 0) return;
}
static int jump_from_thread(void *arg) { longjmp(env, 1); return 0; }
int bail_unmade(void) { longjmp(zeroed, 1); return 0; }
int bail_returned_frame(void) { remember(); longjmp(*saved_buffer, 1); return 0; }
int bail_other_thread(void) {
    if (setjmp(env) == 0) {
        thrd_t id;
        thrd_create(&id, jump_from_thread, 0);
        thrd_join(id, 0);
    }
    return 7;
}
int bail_corrupted_record(void) {
    if (setjmp(env) == 0) {
        env->__record[1] ^= 4;
        longjmp(env, 1);
    }
    return 7;
}
int bail_corrupted_magic(void) {
    if (setjmp(env) == 0) {
        env->__magic ^= 4;
        longjmp(env, 1);
    }
    return 7;
}
int native_setjmp(void *);
int bail_native_buffer(void) {
    native_setjmp(env);
    longjmp(env, 1);
    return 7;
}
`

func compileSetjmpBuiltin(t testing.TB, flavor abi.Flavor) *Program {
	t.Helper()
	symbols := NativeSymbols{}
	lookup, closeLibc, err := openNativeLibc()
	if err != nil {
		t.Skipf("host libc unavailable: %v", err)
	}
	defer closeLibc()
	address, err := lookup("_setjmp")
	if err != nil {
		t.Skipf("_setjmp unavailable: %v", err)
	}
	symbols.Functions = map[string]uintptr{"native_setjmp": address}
	p, err := CompileProgramWithSymbols([]TranslationUnit{
		{Source: setjmpBuiltinSource, Options: SourceOptions{IncludeFS: StandardHeaders()}},
	}, compile.TargetSpec{}, flavor, symbols)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

func TestSetjmpBuiltinJIT(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p := compileSetjmpBuiltin(t, tc.flavor)
			for _, name := range []string{
				"jump_values", "underscore_names", "nested_recursion", "loop_counts", "vla_frames",
				"large_frames", "through_native_frames", "buffer_in_structure", "signal_mask", "threads",
			} {
				t.Run(name, func(t *testing.T) { assertProgramResult(t, p, name, 42) })
			}
			for _, limit := range []uintptr{1, 10, 3000} {
				assertProgramResult(t, p, "deep_frames", 42, limit)
			}
		})
	}
}

// TestSetjmpBuiltinBails runs each failing jump in a child process, because
// the process is supposed to die.
func TestSetjmpBuiltinBails(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	if name := os.Getenv("NYANCC_SETJMP_BAIL"); name != "" {
		flavor := abi.C
		if os.Getenv("NYANCC_SETJMP_FLAVOR") == "go" {
			flavor = abi.Go
		}
		p := compileSetjmpBuiltin(t, flavor)
		_, err := p.Call(name)
		t.Fatalf("%s returned (%v)", name, err)
		return
	}
	trap := "SIGTRAP|SIGILL|illegal instruction|trace/breakpoint trap"
	for _, tc := range []struct{ name, want string }{
		{"bail_unmade", "jmp_buf not created by nyancc's setjmp"},
		{"bail_corrupted_magic", "jmp_buf not created by nyancc's setjmp"},
		{"bail_native_buffer", "jmp_buf not created by nyancc's setjmp"},
		{"bail_returned_frame", "has already returned"},
		{"bail_other_thread", "filled in by another thread or program"},
		{"bail_corrupted_record", trap},
	} {
		for _, flavor := range []string{"c", "go"} {
			t.Run(tc.name+"/"+flavor, func(t *testing.T) {
				cmd := exec.Command(os.Args[0], "-test.run=^TestSetjmpBuiltinBails$")
				cmd.Env = append(os.Environ(), "NYANCC_SETJMP_BAIL="+tc.name, "NYANCC_SETJMP_FLAVOR="+flavor)
				out, err := cmd.CombinedOutput()
				if err == nil {
					t.Fatalf("child survived: %s", out)
				}
				text := strings.ToLower(string(out))
				matched := false
				for _, want := range strings.Split(strings.ToLower(tc.want), "|") {
					matched = matched || strings.Contains(text, want)
				}
				if !matched {
					t.Fatalf("output lacks %q:\n%s", tc.want, out)
				}
				// Go's handler does not report a SIGABRT raised on a thread it did
				// not start.
				if tc.want != trap && tc.name != "bail_other_thread" && !strings.Contains(string(out), "SIGABRT") {
					t.Fatalf("child did not die from SIGABRT:\n%s", out)
				}
			})
		}
	}
}
