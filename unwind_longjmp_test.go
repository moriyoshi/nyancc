//go:build linux && (amd64 || arm64 || 386)

package nyancc

// Tests of -funwind-longjmp (docs/DESIGN-unwind.md, "longjmp"): a longjmp that
// would skip clean-up scopes runs them instead of stopping the program. Each
// program runs in a child test process (unwind_test.go) with
// NYANCC_UNWIND_LONGJMP=1 unless the case says otherwise.

import (
	"strings"
	"testing"
)

var lj = []string{"NYANCC_UNWIND_LONGJMP=1"}

const longjmpPrelude = unwindPrelude + `
#include <setjmp.h>
static jmp_buf jb;
`

var longjmpCases = []unwindCase{
	{name: "one-scope", source: longjmpPrelude + `
static void f(void) { [[nyancc::cleanup(note)]] int a = 1; longjmp(jb, 3); }
int main(void) { int r = setjmp(jb); if (r == 0) f(); printf(" r=%d\n", r); return 0; }`,
		want: "[c1] r=3\n", env: lj},

	{name: "value-zero-becomes-one", source: longjmpPrelude + `
static void f(void) { [[nyancc::cleanup(note)]] int a = 1; longjmp(jb, 0); }
int main(void) { int r = setjmp(jb); if (r == 0) f(); printf(" r=%d\n", r); return 0; }`,
		want: "[c1] r=1\n", env: lj},

	{name: "underscore-and-sig-spellings", source: longjmpPrelude + `
static sigjmp_buf sb;
static void f(int how) { [[nyancc::cleanup(note)]] int a = how; if (how == 1) _longjmp(jb, 2); siglongjmp(sb, 3); }
int main(void) {
    int r = _setjmp(jb); if (r == 0) f(1); printf(" r=%d\n", r);
    r = sigsetjmp(sb, 0); if (r == 0) f(2); printf(" r=%d\n", r);
    return 0;
}`, want: "[c1] r=2\n[c2] r=3\n", env: lj},

	{name: "several-scopes-in-order-and-arguments", source: longjmpPrelude + `
static void note3(int *p) { printf("[n%d]", *p * 10); }
static void leaf(int d) { [[nyancc::cleanup(note)]] int x = d; longjmp(jb, d); }
static void mid(int d) {
    [[nyancc::cleanup(note)]] int a = d;
    [[nyancc::cleanup(note3)]] int b = d + 1;
    [[nyancc::defer]] printf("[defer%d]", d);
    leaf(d + 10);
}
static void top(void) { [[nyancc::cleanup(note)]] int t = 1; mid(2); }
int main(void) { int r = setjmp(jb); if (r == 0) top(); printf(" r=%d\n", r); return 0; }`,
		want: "[c12][defer2][n30][c2][c1] r=12\n", env: lj},

	{name: "over-a-defer", source: longjmpPrelude + `
static void f(void) {
    int n = 5;
    [[nyancc::defer]] printf("[d%d]", n);
    n = 6;
    longjmp(jb, 1);
}
int main(void) { if (setjmp(jb) == 0) f(); printf(" back\n"); return 0; }`,
		want: "[d6] back\n", env: lj},

	{name: "over-a-try-frame-and-the-chain-works-after", source: longjmpPrelude + `
static void g(void) { [[nyancc::cleanup(note)]] int b = 2; longjmp(jb, 1); }
static void f(void) {
    try { [[nyancc::cleanup(note)]] int a = 1; g(); }
    catch (&E, int e) { printf("[wrong]"); }
}
int main(void) {
    if (setjmp(jb) == 0) f();
    printf(" jumped\n");
    try { [[nyancc::cleanup(note)]] int c = 3; raise(&E, 7); } catch (&E, int e) { printf(" caught %d\n", e); }
    if (setjmp(jb) == 0) f();
    try { raise(&E, 8); } catch (&E, int e) { printf(" caught %d\n", e); }
    return 0;
}`, want: "[c2][c1] jumped\n[c3] caught 7\n[c2][c1] caught 8\n", env: lj},

	{name: "out-of-a-try-body-in-the-function-of-the-setjmp", source: longjmpPrelude + `
int main(void) {
    int r = setjmp(jb);
    if (r == 0) {
        try { [[nyancc::cleanup(note)]] int a = 1; longjmp(jb, 4); } catch (&E, int e) { printf("[wrong]"); }
    }
    printf(" r=%d\n", r);
    try { raise(&E, 9); } catch (&E, int e) { printf(" caught %d\n", e); }
    return 0;
}`, want: "[c1] r=4\n caught 9\n", env: lj},

	{name: "out-of-a-try-handler", source: longjmpPrelude + `
static void f(void) {
    try { raise(&E, 1); }
    catch (&E, int e) { [[nyancc::cleanup(note)]] int h = 5; longjmp(jb, 1); }
}
int main(void) {
    if (setjmp(jb) == 0) f();
    try { raise(&E, 2); } catch (&E, int e) { printf(" caught %d\n", e); }
    return 0;
}`, want: "[c5] caught 2\n", env: lj},

	{name: "scope-opened-after-the-setjmp-in-the-same-function", source: longjmpPrelude + `
int main(void) {
    [[nyancc::cleanup(note)]] int outer = 1;
    int r = setjmp(jb);
    if (r == 0) { [[nyancc::cleanup(note)]] int inner = 2; longjmp(jb, 1); }
    printf(" r=%d\n", r);
    return 0;
}`, want: "[c2] r=1\n[c1]", env: lj},

	{name: "same-scope-jumps-run-nothing", source: longjmpPrelude + `
static void leaf(jmp_buf b) { longjmp(b, 3); }
static int f(void) {
    [[nyancc::cleanup(note)]] int a = 1;
    jmp_buf b;
    int r = setjmp(b);
    if (r == 0) leaf(b);
    return r;
}
int main(void) { int r = f(); printf(" r=%d\n", r); return 0; }`, want: "[c1] r=3\n", env: lj},

	{name: "vla-scopes", source: longjmpPrelude + `
static void inner(int n) {
    int v[n];
    for (int i = 0; i < n; i++) v[i] = i;
    [[nyancc::cleanup(note)]] int a = v[n - 1];
    longjmp(jb, 1);
}
static void vla_only(int n) { char big[n]; big[0] = 1; longjmp(jb, 2); }
int main(void) {
    int r = setjmp(jb);
    if (r == 0) inner(5);
    printf(" r=%d\n", r);
    for (int i = 0; i < 200; i++) { if (setjmp(jb) == 0) vla_only(1 << 16); }
    printf("done\n");
    return 0;
}`, want: "[c4] r=1\ndone\n", env: lj},

	{name: "nested-function-chain-from-a-callee-of-a-callee", source: longjmpPrelude + `
static void level(int n) {
    [[nyancc::cleanup(note)]] int a = n;
    if (n == 0) longjmp(jb, 1);
    level(n - 1);
}
int main(void) { if (setjmp(jb) == 0) level(6); printf(" back\n"); return 0; }`,
		want: "[c0][c1][c2][c3][c4][c5][c6] back\n", env: lj},

	{name: "many-jumps-leave-nothing-behind", source: longjmpPrelude + `
static int count;
static void bump(int *p) { count += *p; }
static void level(int n) { [[nyancc::cleanup(bump)]] int a = 1; if (n == 0) longjmp(jb, 1); level(n - 1); }
int main(void) {
    for (int i = 0; i < 20000; i++) if (setjmp(jb) == 0) level(10);
    try { raise(&E, 1); } catch (&E, int e) { }
    printf("%d\n", count);
    return 0;
}`, want: "220000\n", env: lj},

	{name: "jumps-and-raises-interleave", source: longjmpPrelude + `
static int count;
static void bump(int *p) { count += *p; }
static void level(int n, int how) {
    [[nyancc::cleanup(bump)]] int a = 1;
    if (n == 0) { if (how) longjmp(jb, 1); raise(&E, 1); }
    level(n - 1, how);
}
int main(void) {
    for (int i = 0; i < 5000; i++) {
        if (setjmp(jb) == 0) level(6, 1);
        try { level(6, 0); } catch (&E, int e) { }
    }
    printf("%d\n", count);
    return 0;
}`, want: "70000\n", env: lj},

	{name: "callback-through-a-pointer-is-nyancc", source: longjmpPrelude + `
static void cb(void) { [[nyancc::cleanup(note)]] int x = 2; longjmp(jb, 1); }
int main(void) {
    void (*f)(void) = cb;
    if (setjmp(jb) == 0) { [[nyancc::cleanup(note)]] int y = 1; f(); }
    printf(" back\n");
    return 0;
}`, want: "[c2][c1] back\n", env: lj},

	{name: "a-cleanup-may-jump-inside-itself", source: longjmpPrelude + `
static void leaf2(jmp_buf b) { [[nyancc::cleanup(note)]] int z = 9; longjmp(b, 2); }
static void good(int *p) { jmp_buf b; int r = setjmp(b); if (r == 0) leaf2(b); printf("[good%d]", r); }
static void f(void) { [[nyancc::cleanup(good)]] int a = 1; [[nyancc::cleanup(note)]] int c = 3; longjmp(jb, 1); }
int main(void) { if (setjmp(jb) == 0) f(); printf(" back\n"); return 0; }`,
		want: "[c3][c9][good2] back\n", env: lj},

	{name: "a-cleanup-that-jumps-out-bails", source: longjmpPrelude + `
static jmp_buf other;
static void bad(int *p) { longjmp(other, 1); }
static void f(void) { [[nyancc::cleanup(bad)]] int a = 1; [[nyancc::cleanup(note)]] int c = 3; longjmp(jb, 1); }
int main(void) { if (setjmp(other) == 0) { if (setjmp(jb) == 0) f(); printf("[wrong]"); } printf("[wrong]"); return 0; }`,
		bail: "double fault: longjmp out of a clean-up of 'f' that is running during an unwind", forbid: "wrong", env: lj},

	{name: "a-cleanup-that-raises-bails", source: longjmpPrelude + `
static void bad(int *p) { raise(&E, 1); }
static void f(void) { [[nyancc::cleanup(bad)]] int a = 1; longjmp(jb, 1); }
int main(void) { try { if (setjmp(jb) == 0) f(); } catch (&E, int e) { printf("[wrong]"); } return 0; }`,
		bail: "double fault: raise of &E while a clean-up of 'f' is running during an unwind", forbid: "wrong", env: lj},

	{name: "a-cleanup-during-a-raise-that-jumps-out-bails", source: longjmpPrelude + `
static void bad(int *p) { longjmp(jb, 1); }
static void f(void) { [[nyancc::cleanup(bad)]] int a = 1; raise(&E, 1); }
int main(void) { if (setjmp(jb) == 0) { try { f(); } catch (&E, int e) { printf("[wrong]"); } } return 0; }`,
		bail: "double fault: longjmp out of a clean-up of 'f' that is running during an unwind", forbid: "wrong", env: lj},

	{name: "target-scope-already-left-bails", source: longjmpPrelude + `
int main(void) {
    volatile int n = 0;
    {
        [[nyancc::cleanup(note)]] int a = 1;
        if (setjmp(jb) == 0) n = 1;
    }
    if (n == 1) { n = 2; longjmp(jb, 1); }
    printf("[wrong]\n");
    return 0;
}`, bail: "the scope that was active at the setjmp in 'main' has already been left", forbid: "wrong", env: lj},

	{name: "function-returned-still-bails", source: longjmpPrelude + `
static void f(void) { [[nyancc::cleanup(note)]] int a = 1; if (setjmp(jb) == 0) return; }
int main(void) { f(); longjmp(jb, 1); return 0; }`,
		bail: "the function that called setjmp has already returned", env: lj},

	{name: "other-thread-buffer-still-bails", source: longjmpPrelude + `
#include <threads.h>
static int worker(void *arg) { [[nyancc::cleanup(note)]] int a = 1; longjmp(jb, 1); return 0; }
int main(void) {
    thrd_t t;
    if (setjmp(jb) == 0) { thrd_create(&t, worker, 0); thrd_join(t, 0); }
    return 0;
}`, bail: "jmp_buf was filled in by another thread or program", forbid: "[c1]", env: lj},

	{name: "threads-jump-in-their-own-chains", source: longjmpPrelude + `
#include <threads.h>
#include <stdatomic.h>
static atomic_int cleaned;
static void bump(int *p) { atomic_fetch_add(&cleaned, 1); }
static void deep(jmp_buf b, int n) { [[nyancc::cleanup(bump)]] int x = n; if (n == 0) longjmp(b, 7); deep(b, n - 1); }
static int worker(void *arg) {
    int bad = 0;
    for (int i = 0; i < 500; i++) {
        jmp_buf mine;
        int r = setjmp(mine);
        if (r == 0) { [[nyancc::cleanup(bump)]] int a = 0; deep(mine, 3); }
        if (r != 7) bad++;
    }
    return bad;
}
int main(void) {
    thrd_t t[3];
    for (int i = 0; i < 3; i++) thrd_create(&t[i], worker, 0);
    int bad = 0;
    for (int i = 0; i < 3; i++) { int r; thrd_join(t[i], &r); bad += r; }
    printf("bad=%d cleaned=%d\n", bad, atomic_load(&cleaned));
    return 0;
}`, want: "bad=0 cleaned=7500\n", env: lj},

	{name: "native-buffer-still-bails", source: longjmpPrelude + `
int native_setjmp(void *);
static void f(void) { [[nyancc::cleanup(note)]] int a = 1; longjmp(jb, 1); }
int main(void) { native_setjmp(jb); f(); return 0; }`,
		bail: "jmp_buf not created by nyancc's setjmp", forbid: "[c1]", env: []string{"NYANCC_UNWIND_LONGJMP=1", "NYANCC_UNWIND_NATIVE_SETJMP=1"}},

	// Without the flag nothing changed.
	{name: "without-the-flag-one-scope-bails", source: longjmpPrelude + `
static void f(void) { [[nyancc::cleanup(note)]] int a = 1; longjmp(jb, 3); }
int main(void) { int r = setjmp(jb); if (r == 0) f(); printf(" r=%d back\n", r); return 0; }`,
		bail: "longjmp would skip 1 clean-up scope: 'f'", forbid: "back"},

	{name: "without-the-flag-same-function-scope-bails", source: longjmpPrelude + `
int main(void) {
    int r = setjmp(jb);
    if (r == 0) { [[nyancc::cleanup(note)]] int inner = 2; longjmp(jb, 1); }
    printf("back\n");
    return 0;
}`, bail: "longjmp would skip clean-up scopes of 'main'", forbid: "back"},
}

func TestUnwindLongjmp(t *testing.T) {
	for _, fl := range unwindFlavors {
		t.Run(fl.name, func(t *testing.T) {
			for _, tc := range longjmpCases {
				t.Run(tc.name, func(t *testing.T) { checkUnwindCase(t, tc, fl.flavor) })
			}
		})
	}
}

// A boundary in between: a callback that native code calls. A boundary with
// scopes of its own stops the jump (no clean-up has run); a plain one is
// discarded as it always was.
func TestUnwindLongjmpBoundary(t *testing.T) {
	native := TranslationUnit{Source: `#include <stdlib.h>
void glibc_sort(int *v, int (*cmp)(const void *, const void *)) { qsort(v, 4, sizeof v[0], cmp); }
`, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}}
	run := func(cmp string, env ...string) unwindResult {
		return runUnwindUnits(t, []TranslationUnit{{Source: longjmpPrelude + `
void glibc_sort(int *v, int (*cmp)(const void *, const void *));
` + cmp + `
int main(void) {
    int v[4] = {3, 1, 2, 0};
    [[nyancc::cleanup(note)]] int outer = 1;
    if (setjmp(jb) == 0) glibc_sort(v, cmp);
    printf(" back\n");
    return 0;
}`, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}}, native}, env...)
	}
	t.Run("with-scopes-bails", func(t *testing.T) {
		r := run(`static int cmp(const void *a, const void *b) { [[nyancc::cleanup(note)]] int x = 2; longjmp(jb, 1); return 0; }`, lj...)
		if r.code == 0 || !strings.Contains(r.stderr, "longjmp would cross a boundary with clean-up scopes: 'cmp' was entered from native code") || strings.Contains(r.stdout, "[c") {
			t.Errorf("status %d, stdout %q, stderr %s", r.code, r.stdout, firstLines(r.stderr, 3))
		}
	})
	t.Run("inner-scopes-under-a-plain-boundary-bail-at-the-first-run-record", func(t *testing.T) {
		r := run(`static void deep(void) { [[nyancc::cleanup(note)]] int x = 2; longjmp(jb, 1); }
static int cmp(const void *a, const void *b) { deep(); return 0; }`, lj...)
		// cmp has no scope of its own and is a plain boundary: it is discarded, deep's scope runs.
		if r.code != 0 || r.stdout != "[c2] back\n[c1]" {
			t.Errorf("status %d, stdout %q, stderr %s", r.code, r.stdout, firstLines(r.stderr, 3))
		}
	})
	t.Run("plain-boundary-is-discarded", func(t *testing.T) {
		r := run(`static int cmp(const void *a, const void *b) { longjmp(jb, 1); return 0; }`, lj...)
		if r.code != 0 || r.stdout != " back\n[c1]" {
			t.Errorf("status %d, stdout %q, stderr %s", r.code, r.stdout, firstLines(r.stderr, 3))
		}
	})
	t.Run("without-the-flag-bails-as-before", func(t *testing.T) {
		r := run(`static int cmp(const void *a, const void *b) { [[nyancc::cleanup(note)]] int x = 2; longjmp(jb, 1); return 0; }`)
		if r.code == 0 || !strings.Contains(r.stderr, "longjmp would skip 1 clean-up scope: 'cmp'") {
			t.Errorf("status %d, stdout %q, stderr %s", r.code, r.stdout, firstLines(r.stderr, 3))
		}
	})
}

var longjmpSignalCases = []unwindCase{
	{name: "siglongjmp-out-of-a-handler-with-scopes", source: signalPrelude + `
#include <setjmp.h>
#include <stdunwind.h>
static sigjmp_buf jb;
static void hnote(int *p) { say("[hc]"); }
static void hnote2(int *p) { say("[hc2]"); }
static void h(int s) { [[nyancc::cleanup(hnote)]] int a = 1; [[nyancc::cleanup(hnote2)]] int b = 2; say("[h]"); siglongjmp(jb, 5); }
static void report(void) { printf("[printed outside]\n"); fflush(stdout); }
static void (*volatile fp)(void) = report;
static void note(int *p) { printf("[c%d]", *p); }
static int run(void) {
    [[nyancc::cleanup(note)]] int outer = 1;
    int r = sigsetjmp(jb, 1);
    if (r == 0) { [[nyancc::cleanup(note)]] int inner = 2; (raise)(SIGUSR1); say("[not reached]"); }
    return r;
}
int main(void) {
    signal(SIGUSR1, h);
    int r = run();
    printf(" r=%d\n", r);
    fp();
    /* the handler runs again: the thread no longer counts as in a handler (report would have bailed) */
    r = run();
    printf(" r=%d\n", r);
    fp();
    return 0;
}`, want: "[h][hc2][hc][c2][c1] r=5\n[printed outside]\n[h][hc2][hc][c2][c1] r=5\n[printed outside]\n", forbid: "not reached", env: lj},

	{name: "longjmp-out-of-a-handler-still-bails", source: signalPrelude + `
#include <setjmp.h>
static jmp_buf jb;
static void hnote(int *p) { say("[hc]"); }
static void jump(void) { longjmp(jb, 1); }
static void (*volatile fp)(void) = jump;
static void h(int s) { [[nyancc::cleanup(hnote)]] int a = 1; fp(); }
int main(void) {
    signal(SIGUSR1, h);
    if (setjmp(jb) == 0) { (raise)(SIGUSR1); say("[not reached]"); }
    say("[back: wrong]");
    return 0;
}`, bail: "longjmp out of a signal handler: use siglongjmp with a buffer made by sigsetjmp", forbid: "hc", env: lj},
}

func TestUnwindLongjmpSignals(t *testing.T) {
	for _, fl := range unwindFlavors {
		t.Run(fl.name, func(t *testing.T) {
			for _, tc := range longjmpSignalCases {
				t.Run(tc.name, func(t *testing.T) { checkUnwindCase(t, tc, fl.flavor) })
			}
		})
	}
}
