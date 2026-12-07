//go:build linux && (amd64 || arm64 || 386)

package nyancc

// Tests of the built-in context functions (docs/DESIGN-unwind.md 3.3):
// getcontext, setcontext, makecontext and swapcontext on nyancc's own
// implementation. Every program runs in a child test process through the
// unwind harness (TestUnwindChild), in both entry flavors, so a guard that
// stops the program is a normal outcome of a case with a "bail" message.

import (
	"regexp"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

const contextPrelude = `
#include <ucontext.h>
#include <stdio.h>
#include <stdlib.h>
#include <stdunwind.h>
unwind_tag(int) E;
static void note(int *p) { printf("[c%d]", *p); }
static ucontext_t m, c;
static char stk[65536];
static void prepare(ucontext_t *ctx, char *stack, size_t size, void (*fn)(void), ucontext_t *link) {
    getcontext(ctx);
    ctx->uc_stack.ss_sp = stack;
    ctx->uc_stack.ss_size = size;
    ctx->uc_link = link;
    makecontext(ctx, fn, 0);
}
`

// contextSigmaskHelpers read and change the kernel signal mask directly.
const contextSigmaskHelpers = `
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
`

var contextCases = []unwindCase{
	{name: "ping-pong-100000-switches", source: contextPrelude + `
static ucontext_t gen_ctx, a_ctx, b_ctx;
static char stack_a[32768], stack_b[32768];
static long produced, ab_count;
static void gen(void) {
    for (long i = 1;; i++) { produced = i; swapcontext(&gen_ctx, &m); }
}
static void pa(void) {
    for (int i = 0; i < 50000; i++) { ab_count++; swapcontext(&a_ctx, &b_ctx); }
    swapcontext(&a_ctx, &m);
}
static void pb(void) {
    for (;;) { ab_count += 2; swapcontext(&b_ctx, &a_ctx); }
}
int main(void) {
    prepare(&gen_ctx, stk, sizeof stk, gen, &m);
    long sum = 0;
    for (int i = 0; i < 100000; i++) { swapcontext(&m, &gen_ctx); sum += produced; }
    printf("%ld\n", sum);
    prepare(&a_ctx, stack_a, sizeof stack_a, pa, &m);
    prepare(&b_ctx, stack_b, sizeof stack_b, pb, &m);
    swapcontext(&m, &a_ctx);
    printf("%ld\n", ab_count);
    return 0;
}`, want: "5000050000\n150000\n"},

	{name: "zero-to-six-int-arguments", source: contextPrelude + `
#include <limits.h>
static void f0(void) { printf("f0\n"); }
static void f1(int a) { printf("f1 %d\n", a); }
static void f2(int a, int b) { printf("f2 %d %d\n", a, b); }
static void f3(int a, int b, int d) { printf("f3 %d %d %d\n", a, b, d); }
static void f4(int a, int b, int d, int e) { printf("f4 %d %d %d %d\n", a, b, d, e); }
static void f5(int a, int b, int d, int e, int f) { printf("f5 %d %d %d %d %d\n", a, b, d, e, f); }
static void f6(int a, int b, int d, int e, int f, int g) { printf("f6 %d %d %d %d %d %d\n", a, b, d, e, f, g); }
#define RUN(fn, argc, ...) do { \
    getcontext(&c); c.uc_stack.ss_sp = stk; c.uc_stack.ss_size = sizeof stk; c.uc_link = &m; \
    makecontext(&c, (void (*)(void))fn, argc __VA_OPT__(,) __VA_ARGS__); \
    swapcontext(&m, &c); } while (0)
int main(void) {
    RUN(f0, 0);
    RUN(f1, 1, -1);
    RUN(f2, 2, -1, 2);
    RUN(f3, 3, -1, 2, INT_MIN);
    RUN(f4, 4, -1, 2, INT_MIN, INT_MAX);
    RUN(f5, 5, -1, 2, INT_MIN, INT_MAX, 5);
    RUN(f6, 6, -1, 2, INT_MIN, INT_MAX, 5, -6);
    return 0;
}`, want: "f0\nf1 -1\nf2 -1 2\nf3 -1 2 -2147483648\nf4 -1 2 -2147483648 2147483647\nf5 -1 2 -2147483648 2147483647 5\nf6 -1 2 -2147483648 2147483647 5 -6\n"},

	{name: "uc-link-chain-and-remake", source: contextPrelude + `
static ucontext_t a, b, d;
static char sa[16384], sb[16384], sd[16384];
static void fa(void) { printf("a "); }
static void fb(void) { printf("b "); }
static void fd(void) { printf("d "); }
int main(void) {
    for (int round = 0; round < 2; round++) {
        prepare(&a, sa, sizeof sa, fa, &b);
        prepare(&b, sb, sizeof sb, fb, &d);
        prepare(&d, sd, sizeof sd, fd, &m);
        swapcontext(&m, &a);
        printf("main\n");
    }
    return 0;
}`, want: "a b d main\na b d main\n"},

	{name: "coroutine-locals-vla-and-recursion", source: contextPrelude + `
static int fib(int n) { return n < 2 ? n : fib(n - 1) + fib(n - 2); }
static void body(void) {
    int n = 50;
    int v[n];
    for (int i = 0; i < n; i++) v[i] = i * i;
    swapcontext(&c, &m);
    long s = 0;
    for (int i = 0; i < n; i++) s += v[i];
    printf("%ld %d\n", s, fib(20));
}
int main(void) {
    prepare(&c, stk, sizeof stk, body, &m);
    swapcontext(&m, &c);
    printf("between\n");
    swapcontext(&m, &c);
    printf("done\n");
    return 0;
}`, want: "between\n40425 6765\ndone\n"},

	{name: "unaligned-stack-memory", source: contextPrelude + `
static void body(void) {
    volatile double d = 1.5;
    volatile long l = 7;
    printf("%.1f %ld\n", d * 2, l);
}
int main(void) {
    prepare(&c, stk + 3, 20000, body, &m);
    swapcontext(&m, &c);
    printf("done\n");
    return 0;
}`, want: "3.0 7\ndone\n"},

	{name: "raise-inside-a-coroutine-is-caught-inside-it", source: contextPrelude + `
static void inner(int d) { [[nyancc::cleanup(note)]] int x = d; if (d == 3) raise(&E, 30); inner(d + 1); }
static void body(void) {
    try { inner(1); } catch (&E, int v) { printf(" caught %d\n", v); }
    swapcontext(&c, &m);
    try { inner(2); } catch (&E, int v) { printf(" caught again %d\n", v); }
}
int main(void) {
    prepare(&c, stk, sizeof stk, body, &m);
    swapcontext(&m, &c);
    printf("back\n");
    swapcontext(&m, &c);
    printf("done\n");
    return 0;
}`, want: "[c3][c2][c1] caught 30\nback\n[c3][c2] caught again 30\ndone\n"},

	{name: "cleanup-scopes-live-in-suspended-contexts", source: contextPrelude + `
static void thrower(void) { [[nyancc::cleanup(note)]] int b = 9; raise(&E, 5); }
static void body(void) {
    [[nyancc::cleanup(note)]] int a = 1;
    swapcontext(&c, &m);
    printf("[resumed]");
    try { thrower(); } catch (&E, int v) { printf("[co caught %d]", v); }
}
static void run(void) {
    [[nyancc::cleanup(note)]] int outer = 100;
    prepare(&c, stk, sizeof stk, body, &m);
    swapcontext(&m, &c);
    try { thrower(); } catch (&E, int v) { printf(" main caught %d\n", v); }
    swapcontext(&m, &c);
    printf("\nrun ends:");
}
int main(void) {
    run();
    printf("\n");
    return 0;
}`, want: "[c9] main caught 5\n[resumed][c9][co caught 5][c1]\nrun ends:[c100]\n"},

	{name: "set-context-loop-on-one-stack", source: contextPrelude + `
int main(void) {
    volatile int n = 0;
    getcontext(&c);
    n++;
    if (n < 4) setcontext(&c);
    printf("n=%d\n", n);
    return 0;
}`, want: "n=4\n"},

	{name: "set-context-within-a-scope-is-fine", source: contextPrelude + `
static int f(void) {
    [[nyancc::cleanup(note)]] int a = 1;
    volatile int n = 0;
    getcontext(&c);
    n++;
    if (n < 3) setcontext(&c);
    return n;
}
int main(void) { printf(" %d\n", f()); return 0; }`, want: "[c1] 3\n"},

	{name: "exit-from-a-coroutine-with-a-link-chain-depth", source: contextPrelude + `
static ucontext_t cs[8];
static char stacks[8][16384];
static int depth;
static void level(void) {
    int me = depth++;
    if (me < 7) swapcontext(&cs[me], &cs[me + 1]);
    printf("%d ", me);
}
int main(void) {
    for (int i = 0; i < 8; i++) prepare(&cs[i], stacks[i], sizeof stacks[i], level, i ? &cs[i - 1] : &m);
    swapcontext(&m, &cs[0]);
    printf("end\n");
    return 0;
}`, want: "7 6 5 4 3 2 1 0 end\n"},

	{name: "signal-mask-restored-by-set-and-swap-context", source: contextPrelude + contextSigmaskHelpers + `
static volatile int phase;
static void body(void) {
    block_signal(12);
    swapcontext(&c, &m);
    printf("co:%d ", !!(current_mask() & (1UL << 11)));
}
int main(void) {
    int ok = 0;
    unblock_signal(10);
    block_signal(10);
    getcontext(&m);                  /* saved with 10 blocked */
    if (phase == 0) {
        phase = 1;
        unblock_signal(10);
        setcontext(&m);
    }
    ok += !!(current_mask() & (1UL << 9));   /* setcontext restored the saved mask */
    prepare(&c, stk, sizeof stk, body, &m);
    swapcontext(&m, &c);             /* the coroutine blocks 12 and swaps back */
    ok += !(current_mask() & (1UL << 11));   /* swapcontext restored main's mask */
    swapcontext(&m, &c);             /* back into the coroutine: 12 is blocked again */
    unblock_signal(10);
    printf("ok=%d\n", ok);
    return 0;
}`, want: "co:1 ok=2\n"},

	{name: "threads-run-their-own-coroutines", source: contextPrelude + `
#include <threads.h>
unwind_tag(long) T;
struct job { ucontext_t m, c; char stack[32768]; long id, sum; };
static _Thread_local struct job *current;
static void co(void) {
    struct job *j = current;
    for (long i = 1; i <= 2000; i++) {
        try { [[nyancc::cleanup(note)]] int unused = 0; (void)unused; if (i % 500 == 0) raise(&T, j->id); }
        catch (&T, long v) { j->sum += v * 1000; }
        j->sum += i;
        swapcontext(&j->c, &j->m);
    }
}
static int worker(void *arg) {
    struct job j = { .id = (long)arg };
    current = &j;
    getcontext(&j.c);
    j.c.uc_stack.ss_sp = j.stack;
    j.c.uc_stack.ss_size = sizeof j.stack;
    j.c.uc_link = &j.m;
    makecontext(&j.c, co, 0);
    for (int i = 0; i < 2000; i++) swapcontext(&j.m, &j.c);
    long want = 2000L * 2001 / 2 + 4 * j.id * 1000;
    return j.sum == want ? 0 : 1;
}
int main(void) {
    thrd_t th[4];
    for (long i = 0; i < 4; i++) thrd_create(&th[i], worker, (void *)(i + 1));
    int bad = 0;
    for (int i = 0; i < 4; i++) { int r = 0; thrd_join(th[i], &r); bad += r; }
    printf("bad=%d\n", bad);
    return 0;
}`, want: strings.Repeat("[c0]", 4*2000) + "bad=0\n"},

	// Bails: each must stop the process with a one-line message.
	{name: "bail-raise-reaching-the-bottom-of-a-coroutine", source: contextPrelude + `
static void body(void) { raise(&E, 1); }
int main(void) {
    prepare(&c, stk, sizeof stk, body, &m);
    try { swapcontext(&m, &c); } catch (&E, int v) { printf("caught in main\n"); }
    return 0;
}`, bail: "raise of &E reached a boundary: 'makecontext' marks the bottom of a coroutine stack", forbid: "caught"},

	{name: "bail-raise-through-cleanup-scopes-at-the-bottom", source: contextPrelude + `
static void deep(void) { [[nyancc::cleanup(note)]] int a = 1; raise(&E, 1); }
static void body(void) { deep(); }
int main(void) {
    prepare(&c, stk, sizeof stk, body, &m);
    try { swapcontext(&m, &c); } catch (&E, int v) { printf("caught in main\n"); }
    return 0;
}`, bail: "(no clean-up has run)", forbid: "[c1]"},

	{name: "bail-longjmp-from-a-coroutine-to-main", source: contextPrelude + `
#include <setjmp.h>
static jmp_buf jb;
static void body(void) { longjmp(jb, 1); }
int main(void) {
    prepare(&c, stk, sizeof stk, body, &m);
    if (setjmp(jb) == 0) swapcontext(&m, &c);
    printf("back\n");
    return 0;
}`, bail: "jmp_buf was saved in another context", forbid: "back"},

	{name: "bail-longjmp-from-main-to-a-coroutine", source: contextPrelude + `
#include <setjmp.h>
static jmp_buf jb;
static void body(void) {
    if (setjmp(jb) == 0) swapcontext(&c, &m);
    printf("in co\n");
}
int main(void) {
    prepare(&c, stk, sizeof stk, body, &m);
    swapcontext(&m, &c);
    longjmp(jb, 1);
    return 0;
}`, bail: "jmp_buf was saved in another context", forbid: "in co"},

	{name: "bail-glibc-made-context", source: contextPrelude + `
int native_getcontext(void *);
int main(void) {
    native_getcontext(&c);
    setcontext(&c);
    printf("survived\n");
    return 0;
}`, bail: "not filled in by nyancc's getcontext", forbid: "survived", env: []string{"NYANCC_UNWIND_NATIVE_GETCONTEXT=1"}},

	{name: "bail-glibc-made-context-through-swapcontext", source: contextPrelude + `
int native_getcontext(void *);
int main(void) {
    native_getcontext(&c);
    swapcontext(&m, &c);
    printf("survived\n");
    return 0;
}`, bail: "not filled in by nyancc's getcontext", forbid: "survived", env: []string{"NYANCC_UNWIND_NATIVE_GETCONTEXT=1"}},

	{name: "bail-copied-context", source: contextPrelude + `
int main(void) {
    ucontext_t copy;
    getcontext(&c);
    copy = c;
    setcontext(&copy);
    return 0;
}`, bail: "must not be copied"},

	{name: "bail-zeroed-context", source: contextPrelude + `
int main(void) { setcontext(&c); return 0; }`, bail: "not filled in by nyancc's getcontext"},

	{name: "bail-resuming-a-finished-context", source: contextPrelude + `
static void body(void) { printf("body\n"); }
int main(void) {
    prepare(&c, stk, sizeof stk, body, &m);
    swapcontext(&m, &c);
    printf("again\n");
    swapcontext(&m, &c);
    printf("survived\n");
    return 0;
}`, bail: "the context has finished", forbid: "survived"},

	{name: "bail-uc-link-cycle-resumes-a-finished-context", source: contextPrelude + `
static ucontext_t a, b;
static char sa[16384], sb[16384];
static void fa(void) { printf("a "); }
static void fb(void) { printf("b "); }
int main(void) {
    prepare(&a, sa, sizeof sa, fa, &b);
    prepare(&b, sb, sizeof sb, fb, &a);
    swapcontext(&m, &a);
    printf("survived\n");
    return 0;
}`, bail: "the context has finished", forbid: "survived"},

	{name: "bail-resuming-a-context-that-was-left-unsaved", source: contextPrelude + `
static void body(void) { setcontext(&m); }
int main(void) {
    prepare(&c, stk, sizeof stk, body, &m);
    swapcontext(&m, &c);
    printf("again\n");
    setcontext(&c);
    return 0;
}`, bail: "running or was left without being saved"},

	{name: "bail-makecontext-null-stack", source: contextPrelude + `
static void body(void) {}
int main(void) {
    getcontext(&c);
    c.uc_stack.ss_size = 65536;
    makecontext(&c, body, 0);
    return 0;
}`, bail: "uc_stack.ss_sp is null"},

	{name: "bail-makecontext-too-small-stack", source: contextPrelude + `
static void body(void) {}
int main(void) {
    getcontext(&c);
    c.uc_stack.ss_sp = stk;
    c.uc_stack.ss_size = 4096;
    makecontext(&c, body, 0);
    return 0;
}`, bail: "uc_stack.ss_size is too small"},

	{name: "bail-makecontext-unset-stack", source: contextPrelude + `
static void body(void) {}
int main(void) { makecontext(&c, body, 0); return 0; }`, bail: "uc_stack.ss_sp is null"},

	{name: "bail-makecontext-seven-arguments", source: contextPrelude + `
static void body(void) {}
int main(void) {
    getcontext(&c);
    c.uc_stack.ss_sp = stk;
    c.uc_stack.ss_size = sizeof stk;
    makecontext(&c, body, 7, 1, 2, 3, 4, 5, 6, 7);
    return 0;
}`, bail: "more than 6 int arguments"},

	{name: "bail-context-resumed-on-another-thread", source: contextPrelude + `
#include <threads.h>
static ucontext_t made;
static int worker(void *arg) {
    getcontext(&made);
    return 0;
}
int main(void) {
    thrd_t t;
    thrd_create(&t, worker, 0);
    thrd_join(t, 0);
    setcontext(&made);
    return 0;
}`, bail: "saved on another thread"},

	{name: "bail-stack-range-does-not-contain-the-saved-frame", source: contextPrelude + `
static void body(void) {
    for (;;) swapcontext(&c, &m);
}
int main(void) {
    prepare(&c, stk, sizeof stk, body, &m);
    swapcontext(&m, &c);
    c.uc_mcontext.__frame += 1UL << 30;
    swapcontext(&m, &c);
    return 0;
}`, bail: "stack range of the context does not contain its saved stack pointer"},

	{name: "bail-code-runs-outside-the-stack-range-of-its-context", source: contextPrelude + `
static void body(void) { swapcontext(&c, &m); }
int main(void) {
    prepare(&c, stk, sizeof stk, body, &m);
    c.uc_mcontext.__stack_hi = c.uc_mcontext.__stack_lo + 4096;
    c.uc_mcontext.__frame = c.uc_mcontext.__stack_lo + 100;
    swapcontext(&m, &c);
    return 0;
}`, bail: "outside the stack range of the running context"},

	{name: "bail-set-context-would-skip-a-cleanup-scope", source: contextPrelude + `
static void f(void) { [[nyancc::cleanup(note)]] int a = 1; setcontext(&c); }
int main(void) {
    volatile int n = 0;
    getcontext(&c);
    if (n++ == 0) f();
    printf("back\n");
    return 0;
}`, bail: "longjmp would skip 1 clean-up scope: 'f'", forbid: "back"},

	{name: "bail-set-context-into-a-returned-frame", source: contextPrelude + `
static void deep(int n) { if (n) deep(n - 1); else getcontext(&c); }
int main(void) {
    deep(20);
    setcontext(&c);
    return 0;
}`, bail: "has already returned"},
}

func TestContextBuiltin(t *testing.T) {
	skipOnILP32Host(t)
	for _, fl := range unwindFlavors {
		t.Run(fl.name, func(t *testing.T) {
			for _, tc := range contextCases {
				t.Run(tc.name, func(t *testing.T) { checkUnwindCase(t, tc, fl.flavor) })
			}
		})
	}
}

// -fucontext-no-sigmask: no system call per switch, and the mask is not
// restored by setcontext or swapcontext.
func TestContextNoSigmask(t *testing.T) {
	skipOnILP32Host(t)
	source := contextPrelude + contextSigmaskHelpers + `
static volatile int phase;
int main(void) {
    unblock_signal(10);
    block_signal(10);
    getcontext(&m);
    if (phase == 0) {
        phase = 1;
        unblock_signal(10);
        setcontext(&m);
    }
    printf("restored=%d\n", !!(current_mask() & (1UL << 9)));
    return 0;
}`
	for _, tc := range []struct{ env, want string }{{"", "restored=1\n"}, {"1", "restored=0\n"}} {
		for _, fl := range unwindFlavors {
			t.Run(fl.name+"/no-sigmask="+tc.env, func(t *testing.T) {
				r := runUnwindProgram(t, source, fl.flavor, "NYANCC_UCONTEXT_NO_SIGMASK="+tc.env)
				if r.code != 0 || r.stdout != tc.want {
					t.Fatalf("status %d stdout %q (want %q)\n%s", r.code, r.stdout, tc.want, firstLines(r.stderr, 4))
				}
			})
		}
	}
}

// The context built-ins are errors where the design says so.
func TestContextCompileErrors(t *testing.T) {
	for _, tc := range []struct{ name, source, want string }{
		{"address-of-getcontext", "#include <ucontext.h>\nint (*p)(ucontext_t *) = getcontext;\n", "address of the built-in getcontext"},
		{"address-of-swapcontext", "#include <ucontext.h>\nvoid *p(void) { return (void *)&swapcontext; }\n", "address of the built-in swapcontext"},
		{"address-of-setcontext", "#include <ucontext.h>\nint (*p)(const ucontext_t *) = &setcontext;\n", "address of the built-in setcontext"},
		{"address-of-makecontext", "#include <ucontext.h>\nvoid *p(void) { return (void *)makecontext; }\n", "address of the built-in makecontext"},
		{"getcontext-in-arithmetic", "#include <ucontext.h>\nint f(ucontext_t *c) { return 1 + getcontext(c); }\n", "getcontext invocation in an invalid context"},
		{"swapcontext-as-argument", "#include <ucontext.h>\nint g(int);\nint f(ucontext_t *a, ucontext_t *b) { return g(swapcontext(a, b)); }\n", "swapcontext invocation in an invalid context"},
		{"swapcontext-returned", "#include <ucontext.h>\nint f(ucontext_t *a, ucontext_t *b) { return swapcontext(a, b); }\n", "swapcontext invocation in an invalid context"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CompileProgram([]TranslationUnit{{Source: tc.source, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, abi.C)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			if !regexp.MustCompile(`:\d+:\d+:`).MatchString(err.Error()) {
				t.Errorf("error has no location: %v", err)
			}
		})
	}
}

// Go assembly, .syso and Go object entries cannot hold contexts: the Go
// runtime owns and moves goroutine stacks.
func TestContextUnsupportedInGoOutput(t *testing.T) {
	skipOnILP32Host(t)
	source := "#include <ucontext.h>\nint f(void) { ucontext_t a; (void)getcontext(&a); return 0; }\n"
	units := []TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}
	if _, _, err := EmitGoAssemblyPackageUnits(units, compile.TargetSpec{}, "p", nil); err == nil || !strings.Contains(err.Error(), "getcontext is unavailable in Go assembly") {
		t.Errorf("Go assembly: error = %v", err)
	}
	if _, err := EmitObjectUnits(units, compile.TargetSpec{}, abi.Go); err == nil || !strings.Contains(err.Error(), "context functions") {
		t.Errorf("Go object entries: error = %v", err)
	}
}
