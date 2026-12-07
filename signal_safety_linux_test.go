//go:build linux && (amd64 || arm64 || 386)

package nyancc

// Run-time tests of the async-signal-safety guard (docs/DESIGN-unwind.md 2.4,
// signal_runtime.go, library/signal.c): real signals delivered with kill and
// raise, the entry thunk, and the fail-stop checks. A failed guard ends the
// process, so every program runs in a child test process (unwind_test.go).

import (
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/nyanjit/nyancc/internal/frontend"
)

const signalPrelude = `
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <errno.h>
long write(int, const void *, unsigned long);
int getpid(void);
static void say(const char *s) { write(1, s, strlen(s)); }
`

var signalCases = []unwindCase{
	{name: "handler-runs-and-errno-is-preserved", source: signalPrelude + `
static volatile sig_atomic_t got;
static void h(int s) { got = s; say("[in handler]"); errno = 99; }
int main(void) {
    signal(SIGUSR1, h);
    errno = 7;
    raise(SIGUSR1);
    say("[back]");
    if (got != SIGUSR1 || errno != 7) return 1;
    return 0;
}`, want: "[in handler][back]"},

	{name: "errno-preserved-across-a-handler-that-calls-write-with-a-bad-fd", source: signalPrelude + `
static void h(int s) { write(-1, "x", 1); }
int main(void) {
    signal(SIGUSR1, h);
    errno = 0;
    int r = (int)write(1, "a", 1);
    int e = errno;
    kill(getpid(), SIGUSR1);
    if (errno != e || r != 1) return 1;
    say("ok");
    return 0;
}`, want: "aok"},

	{name: "kill-self-delivers-and-nested-handlers-run", source: signalPrelude + `
int pthread_kill(unsigned long, int);
unsigned long pthread_self(void);
static void h2(int s) { say("[2]"); }
static void h1(int s) { say("[1<"); pthread_kill(pthread_self(), SIGUSR2); say(">]"); }
int main(void) {
    signal(SIGUSR1, h1);
    signal(SIGUSR2, h2);
    pthread_kill(pthread_self(), SIGUSR1);
    say("[done]");
    return 0;
}`, want: "[1<[2]>][done]"},

	// kill(getpid()) is delivered to some thread of the process, which in a
	// JIT run is not necessarily this one: wait for it.
	{name: "kill-self-is-delivered-to-the-process", source: signalPrelude + `
static volatile sig_atomic_t got;
static void h(int s) { say("[h]"); got = s; }
int main(void) {
    signal(SIGUSR2, h);
    kill(getpid(), SIGUSR2);
    for (long i = 0; i < 2000000000L && !got; i++) ;
    if (got != SIGUSR2) return 1;
    say("[done]");
    return 0;
}`, want: "[h][done]"},

	{name: "signal-returns-the-handler-the-program-installed", source: signalPrelude + `
static void h1(int s) {}
static void h2(int s) {}
int main(void) {
    void (*original)(int) = signal(SIGUSR1, h1);
    if (original == SIG_ERR || original == h1) return 1;
    if (signal(SIGUSR1, h2) != h1) return 2;
    if (signal(SIGUSR1, SIG_IGN) != h2) return 3;
    if (signal(SIGUSR1, h1) != SIG_IGN) return 4;
    if (signal(SIGUSR1, SIG_DFL) != h1) return 5;
    if (signal(SIGUSR1, SIG_IGN) != SIG_DFL) return 6;
    errno = 0;
    if (signal(-1, h1) != SIG_ERR || errno == 0) return 7;
    say("ok");
    return 0;
}`, want: "ok"},

	{name: "sigaction-with-siginfo-mask-and-old-action", source: signalPrelude + `
static volatile int signo, from;
static void h(int s, siginfo_t *info, void *ctx) {
    signo = info->si_signo;
    from = info->si_pid;
    say("[siginfo]");
}
static void plain(int s) { say("[plain]"); }
int main(void) {
    struct sigaction sa = {0}, old = {0}, again = {0};
    sa.sa_sigaction = h;
    sa.sa_flags = SA_SIGINFO | SA_RESTART;
    sigemptyset(&sa.sa_mask);
    sigaddset(&sa.sa_mask, SIGUSR2);
    if (sigaction(SIGUSR1, &sa, &old) != 0 || old.sa_handler == plain) return 1;
    raise(SIGUSR1);
    if (signo != SIGUSR1 || from != getpid()) return 2;
    struct sigaction pl = {0};
    pl.sa_handler = plain;
    if (sigaction(SIGUSR1, &pl, &again) != 0) return 3;
    if (!(again.sa_flags & SA_SIGINFO) || again.sa_sigaction != h || !sigismember(&again.sa_mask, SIGUSR2)) return 4;
    raise(SIGUSR1);
    struct sigaction query = {0};
    if (sigaction(SIGUSR1, 0, &query) != 0 || query.sa_handler != plain) return 5;
    return 0;
}`, want: "[siginfo][plain]"},

	{name: "blocked-signal-is-delivered-on-unblock", source: signalPrelude + `
static volatile sig_atomic_t n;
static void h(int s) { n++; }
int main(void) {
    sigset_t set, old;
    signal(SIGUSR1, h);
    sigemptyset(&set);
    sigaddset(&set, SIGUSR1);
    sigprocmask(SIG_BLOCK, &set, &old);
    kill(getpid(), SIGUSR1);
    if (n != 0) return 1;
    sigprocmask(SIG_SETMASK, &old, 0);
    if (n != 1) return 2;
    say("ok");
    return 0;
}`, want: "ok"},

	{name: "volatile-sig-atomic-and-lock-free-atomics", source: signalPrelude + `
#include <stdatomic.h>
static volatile sig_atomic_t flag;
static atomic_int counter;
static atomic_flag lock = ATOMIC_FLAG_INIT;
static void h(int s) {
    flag = s;
    atomic_fetch_add(&counter, 1);
    if (!atomic_flag_test_and_set(&lock)) say("[locked]");
    atomic_signal_fence(memory_order_seq_cst);
}
int main(void) {
    signal(SIGUSR1, h);
    for (int i = 0; i < 3; i++) raise(SIGUSR1);
    atomic_flag_clear(&lock);
    if (flag != SIGUSR1 || atomic_load(&counter) != 3) return 1;
    return 0;
}`, want: "[locked]"},

	{name: "handler-by-token-pasted-attribute-and-macro", source: signalPrelude + `
#define PASTE(a, b) a##b
#define HANDLER [[nyancc::PASTE(signal_, handler)]]
#define INSTALL(sig, fn) signal(sig, fn)
HANDLER static void h(int s) { say("[h]"); }
int main(void) { INSTALL(SIGUSR1, h); raise(SIGUSR1); say("[end]"); return 0; }`, want: "[h][end]"},

	{name: "unsafe-call-through-a-pointer-outside-a-handler-is-fine", source: signalPrelude + `
static void report(void) { printf("report\n"); fflush(stdout); }
static void (*volatile fp)(void) = report;
static int (*volatile pf)(const char *, ...) = printf;
static void h(int s) { say("[h]"); }
int main(void) {
    signal(SIGUSR1, h);
    fp(); pf("native\n"); fflush(stdout);
    raise(SIGUSR1);
    fp();
    return 0;
}`, want: "report\nnative\n[h]report\n"},

	{name: "indirect-call-to-a-function-that-prints-bails", source: signalPrelude + `
static void helper(void) { printf("unsafe\n"); }
static void (*volatile fp)(void) = helper;
static void h(int s) { say("[h]"); fp(); say("[not reached]"); }
int main(void) { signal(SIGUSR1, h); raise(SIGUSR1); say("[not reached]"); return 0; }`,
		bail: "nyancc: async-signal-safety: call to 'printf' from a signal handler", want: "[h]", forbid: "not reached"},

	{name: "indirect-call-of-a-native-function-bails", source: signalPrelude + `
static int (*volatile pf)(const char *, ...) = printf;
static void h(int s) { say("[h]"); pf("x\n"); say("[not reached]"); }
int main(void) { signal(SIGUSR1, h); raise(SIGUSR1); return 0; }`,
		bail: "call to 'printf' from a signal handler", want: "[h]", forbid: "not reached"},

	{name: "indirect-call-through-a-table-of-library-functions-bails", source: signalPrelude + `
static void *(*volatile table[])(unsigned long) = { malloc };
static void h(int s) { void *p = table[0](16); say("[not reached]"); }
int main(void) { free(table[0](1)); signal(SIGUSR1, h); raise(SIGUSR1); return 0; }`,
		bail: "call to 'malloc' from a signal handler", forbid: "not reached"},

	{name: "exit-and-atexit-through-pointers-bail", source: signalPrelude + `
static void (*volatile ex)(int) = (void (*)(int))exit;
static void h(int s) { ex(0); say("[not reached]"); }
int main(void) { signal(SIGUSR1, h); raise(SIGUSR1); return 0; }`,
		bail: "call to 'exit' from a signal handler", forbid: "not reached"},

	{name: "handler-installed-through-a-wrapper-is-guarded-at-run-time", source: signalPrelude + `
/* The compiler cannot see that helper is a handler: install passes a
   parameter to signal. */
static void install(int sig, void (*fn)(int)) { signal(sig, fn); }
static void h(int s) { say("[h]"); printf("unsafe\n"); say("[not reached]"); }
int main(void) { install(SIGUSR1, h); raise(SIGUSR1); return 0; }`,
		bail: "call to 'printf' from a signal handler", want: "[h]", forbid: "not reached"},

	{name: "handler-installed-through-sigaction-wrapper-is-guarded", source: signalPrelude + `
static void install(int sig, void (*fn)(int)) { struct sigaction sa = {0}; sa.sa_handler = fn; sigaction(sig, &sa, 0); }
static void h(int s) { char *p = malloc(4); say("[not reached]"); }
int main(void) { install(SIGUSR1, h); raise(SIGUSR1); return 0; }`,
		bail: "call to 'malloc' from a signal handler", forbid: "not reached"},

	{name: "function-declared-unsafe-and-reached-through-a-pointer-bails", source: signalPrelude + `
[[nyancc::async_signal_unsafe]] static void slow(void) { say("[slow]"); }
static void (*volatile fp)(void) = slow;
static void h(int s) { fp(); say("[not reached]"); }
int main(void) { fp(); signal(SIGUSR1, h); raise(SIGUSR1); return 0; }`,
		bail: "call to 'slow' from a signal handler", want: "[slow]", forbid: "not reached"},

	{name: "function-declared-safe-is-not-checked", source: signalPrelude + `
[[nyancc::async_signal_safe]] int custom(int);
int custom(int x) { return x + 1; }
static int (*volatile fp)(int) = custom;
static void h(int s) { if (fp(1) == 2) say("[ok]"); }
int main(void) { signal(SIGUSR1, h); raise(SIGUSR1); return 0; }`, want: "[ok]"},

	{name: "raise-in-a-handler-with-its-own-try-is-caught", source: signalPrelude + `
#include <stdunwind.h>
unwind_tag(int) E;
static void thrower(int s) { raise(&E, s * 2); }
static void h(int s) {
    try { thrower(s); } catch (&E, int v) { say("[caught]"); if (v != s * 2) say("[wrong]"); }
}
int main(void) { signal(SIGUSR1, h); (raise)(SIGUSR1); say("[end]"); return 0; }`,
		want: "[caught][end]"},

	{name: "raise-in-a-handler-with-only-an-outer-try-bails", source: signalPrelude + `
#include <stdunwind.h>
unwind_tag(int) E;
unwind_tag(int) F;
static void h(int s) {
    try { raise(&E, 1); } catch (&F, int v) { say("[wrong]"); }
}
int main(void) {
    signal(SIGUSR1, h);
    try { (raise)(SIGUSR1); } catch (&E, int v) { say("[outer caught: wrong]"); }
    return 0;
}`, bail: "raise of &E reached a boundary", forbid: "wrong"},

	{name: "siglongjmp-out-of-a-handler-restores-the-guard", source: signalPrelude + `
#include <setjmp.h>
static sigjmp_buf jb;
static int jumped;
static void h(int s) { if (!jumped++) { say("[h]"); siglongjmp(jb, 1); } say("[h again]"); }
static void report(void) { printf("[printed outside]\n"); fflush(stdout); }
static void (*volatile fp)(void) = report;
int main(void) {
    signal(SIGUSR1, h);
    if (sigsetjmp(jb, 1) == 0) { raise(SIGUSR1); say("[not reached]"); }
    fp();
    /* the handler runs again: SIGUSR1 is not left blocked, and the thread no
       longer counts as inside a handler (report would have bailed) */
    raise(SIGUSR1);
    fp();
    return 0;
}`, want: "[h][printed outside]\n[h again][printed outside]\n", forbid: "not reached"},

	{name: "longjmp-out-of-a-handler-bails", source: signalPrelude + `
#include <setjmp.h>
static jmp_buf jb;
static void jump(void) { longjmp(jb, 1); }
static void (*volatile fp)(void) = jump;
static void h(int s) { fp(); say("[not reached]"); }
int main(void) {
    signal(SIGUSR1, h);
    if (setjmp(jb) == 0) { raise(SIGUSR1); say("[not reached]"); }
    say("[back: wrong]");
    return 0;
}`, bail: "longjmp out of a signal handler: use siglongjmp with a buffer made by sigsetjmp", forbid: "wrong"},

	{name: "siglongjmp-to-a-setjmp-buffer-from-a-handler-bails", source: signalPrelude + `
#include <setjmp.h>
static jmp_buf jb;
static void jump(void) { siglongjmp((struct __nyancc_jmp_buf *)jb, 1); }
static void (*volatile fp)(void) = jump;
static void h(int s) { fp(); say("[not reached]"); }
int main(void) {
    signal(SIGUSR1, h);
    if (setjmp(jb) == 0) { raise(SIGUSR1); say("[not reached]"); }
    say("[back: wrong]");
    return 0;
}`, bail: "longjmp out of a signal handler", forbid: "wrong"},

	{name: "handler-inside-a-coroutine", source: signalPrelude + `
#include <ucontext.h>
static ucontext_t main_ctx, co_ctx;
static char stack[65536];
static volatile int seen;
static void h(int s) { seen++; say("[h]"); }
static void coroutine(void) {
    say("[co]");
    raise(SIGUSR1);
    say("[co again]");
    raise(SIGUSR1);
    swapcontext(&co_ctx, &main_ctx);
}
int main(void) {
    signal(SIGUSR1, h);
    getcontext(&co_ctx);
    co_ctx.uc_stack.ss_sp = stack;
    co_ctx.uc_stack.ss_size = sizeof stack;
    co_ctx.uc_link = &main_ctx;
    makecontext(&co_ctx, coroutine, 0);
    swapcontext(&main_ctx, &co_ctx);
    say("[main]");
    return seen == 2 ? 0 : 1;
}`, want: "[co][h][co again][h][main]"},

	{name: "handler-inside-a-coroutine-bails-on-an-unsafe-pointer-call", source: signalPrelude + `
#include <ucontext.h>
static ucontext_t main_ctx, co_ctx;
static char stack[65536];
static void helper(void) { puts("unsafe"); }
static void (*volatile fp)(void) = helper;
static void h(int s) { fp(); say("[not reached]"); }
static void coroutine(void) { raise(SIGUSR1); swapcontext(&co_ctx, &main_ctx); }
int main(void) {
    signal(SIGUSR1, h);
    getcontext(&co_ctx);
    co_ctx.uc_stack.ss_sp = stack;
    co_ctx.uc_stack.ss_size = sizeof stack;
    co_ctx.uc_link = &main_ctx;
    makecontext(&co_ctx, coroutine, 0);
    swapcontext(&main_ctx, &co_ctx);
    return 0;
}`, bail: "call to 'puts' from a signal handler", forbid: "not reached"},

	{name: "bundled-qsort-through-a-pointer-bails", source: signalPrelude + `
#include <stdunwind.h>
static int cmp(const void *a, const void *b) { return *(const int *)a - *(const int *)b; }
static void (*volatile sorter)(void *, unsigned long, unsigned long, int (*)(const void *, const void *)) = qsort;
static void h(int s) { int v[3] = {3, 1, 2}; sorter(v, 3, 4, cmp); say("[not reached]"); }
int main(void) {
    int v[3] = {3, 1, 2};
    sorter(v, 3, 4, cmp);
    signal(SIGUSR1, h);
    (raise)(SIGUSR1);
    return 0;
}`, bail: "call to 'qsort' from a signal handler", forbid: "not reached"},

	// The depth is per thread: while one thread is inside a handler, another
	// may call anything.
	{name: "another-thread-may-call-unsafe-functions-while-a-handler-runs", source: signalPrelude + `
#include <threads.h>
int pthread_kill(unsigned long, int);
unsigned long pthread_self(void);
static volatile int ready, in_handler, release, done;
static volatile unsigned long worker_id;
static void h(int s) { in_handler = 1; while (!release) ; say("[h left]"); }
static void report(void) { printf("[main printed]\n"); fflush(stdout); }
static void (*volatile fp)(void) = report;
static int worker(void *arg) {
    worker_id = pthread_self();
    ready = 1;
    while (!done) ;
    return 0;
}
int main(void) {
    thrd_t t;
    signal(SIGUSR1, h);
    thrd_create(&t, worker, 0);
    while (!ready) ;
    pthread_kill(worker_id, SIGUSR1);
    while (!in_handler) ;
    fp();
    release = 1;
    done = 1;
    thrd_join(t, 0);
    return 0;
}`, want: "[main printed]\n[h left]"},

	// Signals arrive at any instruction of a function that registers a
	// record, pushes, pops and raises (docs/DESIGN-unwind.md, chain design):
	// the handler pushes and pops records of its own and raises inside a try.
	{name: "signals-arriving-during-chain-operations-leave-the-chain-consistent", source: signalPrelude + `
#include <threads.h>
#include <stdunwind.h>
int pthread_kill(unsigned long, int);
unsigned long pthread_self(void);
unwind_tag(int) E;
static volatile long hcount, mcount;
static volatile int done;
static volatile unsigned long main_id;
static void hnote(int *p) { hcount += *p; }
static void mnote(int *p) { mcount += *p; }
static void hwork(void) {
    [[nyancc::cleanup(hnote)]] int x = 1;
    try { raise(&E, 1); } catch (&E, int v) { hcount += v; }
}
static void h(int s) { hwork(); }
static void mwork(int i) {
    [[nyancc::cleanup(mnote)]] int a = 1;
    [[nyancc::cleanup(mnote)]] int b = 2;
    if (i % 3 == 0) raise(&E, 7);
}
static int hammer(void *arg) {
    for (int i = 0; i < 4000; i++) {
        pthread_kill(main_id, SIGUSR1);
        thrd_yield();
    }
    done = 1;
    return 0;
}
int main(void) {
    thrd_t t;
    long caught = 0, rounds = 0;
    main_id = pthread_self();
    signal(SIGUSR1, h);
    thrd_create(&t, hammer, 0);
    while (!done || rounds < 3000) {
        try { mwork((int)rounds); } catch (&E, int v) { caught += v; }
        rounds++;
    }
    thrd_join(t, 0);
    long expected_caught = 0, expected_m = 0;
    for (long i = 0; i < rounds; i++) {
        expected_m += 3;
        if (i % 3 == 0) expected_caught += 7;
    }
    if (caught != expected_caught || mcount != expected_m) return 1;
    if (hcount < 2) return 2;
    say("ok");
    return 0;
}`, want: "ok"},

	// The user's assertion silences the compiler's check, not the check the
	// bundled library function makes itself.
	{name: "bundled-qsort-checks-itself-even-when-declared-safe", source: signalPrelude + `
#include <stdunwind.h>
[[nyancc::async_signal_safe]] void qsort(void *, unsigned long, unsigned long, int (*)(const void *, const void *));
static int cmp(const void *a, const void *b) { return *(const int *)a - *(const int *)b; }
static void h(int s) { int v[3] = {3, 1, 2}; say("[h]"); qsort(v, 3, 4, cmp); say("[not reached]"); }
int main(void) { signal(SIGUSR1, h); (raise)(SIGUSR1); return 0; }`,
		bail: "call to 'qsort' from a signal handler", want: "[h]", forbid: "not reached"},

	{name: "a-handler-that-is-also-called-normally-keeps-working", source: signalPrelude + `
static int calls;
static void h(int s) { calls++; }
int main(void) {
    signal(SIGUSR1, h);
    h(0);
    raise(SIGUSR1);
    h(0);
    printf("%d\n", calls);
    return 0;
}`, want: "3\n"},
}

func TestSignalSafetyRun(t *testing.T) {
	skipOnILP32Host(t)
	for _, fl := range unwindFlavors {
		t.Run(fl.name, func(t *testing.T) {
			for _, tc := range signalCases {
				t.Run(tc.name, func(t *testing.T) { checkUnwindCase(t, tc, fl.flavor) })
			}
		})
	}
}

// A function whose address nobody takes and that no handler reaches carries no
// check, and a program that does not use signal handlers is not touched
// (docs/DESIGN-unwind.md 2.4: "no check where provably unreachable").
func TestSignalSafetyNoCheckWhereUnreachable(t *testing.T) {
	count := func(src string) (checks int, units int) {
		t.Helper()
		var parsed []*frontend.IntTranslationUnit
		unit, err := translateIntUnitForTarget(TranslationUnit{Source: src, Options: SourceOptions{Name: "a.c", Hosted: true, IncludeFS: StandardHeaders()}}, "arm64")
		if err != nil {
			t.Fatal(err)
		}
		parsed = append(parsed, unit)
		out, err := checkAsyncSignalSafety(parsed, "arm64")
		if err != nil {
			t.Fatal(err)
		}
		for _, u := range out {
			frontend.WalkUnitExpressions(u, func(e *frontend.IntExpression) {
				if e.Op == "call" && e.Callee != nil && (e.Callee.Name == asuCheckSymbol || e.Callee.Name == asuTargetSymbol) {
					checks++
				}
			})
		}
		return checks, len(out)
	}
	if c, n := count(`#include <stdio.h>
static void a(void) { printf("a"); }
int main(void) { a(); return 0; }`); c != 0 || n != 1 {
		t.Errorf("a program with no handler: %d checks, %d units", c, n)
	}
	if c, _ := count(signalPrelude + `
static void unrelated(void) { printf("never from a handler"); }
static void h(int s) { say("x"); }
int main(void) { signal(SIGUSR1, h); unrelated(); return 0; }`); c != 0 {
		t.Errorf("function no handler reaches and nobody points to: %d checks", c)
	}
	if c, _ := count(signalPrelude + `
static void pointed(void) { printf("p"); }
static void h(int s) { say("x"); }
int main(void) { signal(SIGUSR1, h); void (*volatile f)(void) = pointed; f(); return 0; }`); c != 1 {
		t.Errorf("function whose address is taken: %d checks, want 1", c)
	}
}

func TestSignalSafetyDiagnosticFromTheDriverPath(t *testing.T) {
	r := runUnwindProgram(t, signalPrelude+`
static void h(int s) { printf("x"); }
int main(void) { signal(SIGUSR1, h); return 0; }`, abi.C)
	if r.code != 250 || !strings.Contains(r.stderr, "COMPILE ERROR: <stdin>:") || !strings.Contains(r.stderr, `call to "printf" in a signal handler`) {
		t.Fatalf("code %d: %s", r.code, firstLines(r.stderr, 6))
	}
}
