//go:build linux && (amd64 || arm64 || 386)

package nyancc

import "testing"

// A C function whose frame exceeds 496 bytes is entered by native code (a
// thread start, a callback) and calls other native functions. Its saved frame
// pointer was kept below SP, where the callee's frame overwrote it, so the
// native caller resumed with a garbage frame pointer (glibc's start_thread
// then crashed or asserted). The frame record is now at the frame's bottom.
func TestAuditR4ThreadBigFrameCallsNative(t *testing.T) {
	audit7Run(t, false, `#include <stdio.h>
#include <string.h>
#include <threads.h>
static int worker(void *p) {
    char big[900];
    snprintf(big, sizeof big, "%d:%s:%.1f", *(int *)p, "x", 1.5);
    return (int)strlen(big);
}
int f(void) {
    thrd_t t[4];
    int arg = 7, sum = 0;
    for (int round = 0; round < 20; round++) {
        for (int i = 0; i < 4; i++) if (thrd_create(&t[i], worker, &arg) != thrd_success) return -1;
        for (int i = 0; i < 4; i++) { int r; if (thrd_join(t[i], &r) != thrd_success) return -2; sum += r; }
    }
    return sum;
}
`, 80*7)
}

// Data-race-free programs with atomics of every size, a mutex, a recursive
// mutex, a condition variable, thread_local and call_once must give defined
// results on every thread count (5.1.2.4).
func TestAuditR4ThreadsAtomicsDefinedResult(t *testing.T) {
	skipOnILP32Host(t)
	audit7Run(t, false, `#include <stdatomic.h>
#include <stdint.h>
#include <threads.h>
#include <complex.h>
enum { N = 6, M = 3000 };
static atomic_schar a8; static atomic_ushort a16; static atomic_int a32; static atomic_ullong a64;
static _Atomic double ad; static _Atomic float af; static _Atomic long double al;
static _Atomic(_Complex double) ac;
struct big { long v[6]; };
static _Atomic struct big ab; static atomic_int torn;
static atomic_flag spin = ATOMIC_FLAG_INIT; static long guarded;
static mtx_t m, rm; static cnd_t cv; static int counter, rcounter, ready;
static thread_local int tl = 5;
static once_flag once = ONCE_FLAG_INIT; static int once_n;
static void init(void) { once_n++; }
static int worker(void *a) {
    call_once(&once, init);
    tl += (int)(intptr_t)a;
    for (int i = 0; i < M; i++) {
        atomic_fetch_add(&a8, 1); atomic_fetch_add(&a16, 1); atomic_fetch_add(&a32, 1); atomic_fetch_add(&a64, 1);
        ad += 1.0; af += 1.0f; al += 1.0L;
        _Complex double c = ac; if (creal(c) != cimag(c)) atomic_fetch_add(&torn, 1);
        ac = (_Complex double)(i + i * I);
        struct big v; for (int k = 0; k < 6; k++) v.v[k] = (long)a * 1000000 + i;
        ab = v; struct big r = ab; for (int k = 1; k < 6; k++) if (r.v[k] != r.v[0]) atomic_fetch_add(&torn, 1);
        while (atomic_flag_test_and_set_explicit(&spin, memory_order_acquire)) thrd_yield();
        guarded++; atomic_flag_clear_explicit(&spin, memory_order_release);
        mtx_lock(&m); counter++; mtx_unlock(&m);
        mtx_lock(&rm); mtx_lock(&rm); rcounter++; mtx_unlock(&rm); mtx_unlock(&rm);
    }
    mtx_lock(&m); ready++; cnd_broadcast(&cv); mtx_unlock(&m);
    return tl;
}
int f(void) {
    thrd_t t[N];
    if (mtx_init(&m, mtx_plain) || mtx_init(&rm, mtx_plain | mtx_recursive) || cnd_init(&cv)) return 0;
    for (int i = 0; i < N; i++) if (thrd_create(&t[i], worker, (void *)(intptr_t)i) != thrd_success) return 0;
    mtx_lock(&m); while (ready < N) cnd_wait(&cv, &m); mtx_unlock(&m);
    int sum = 0;
    for (int i = 0; i < N; i++) { int r; thrd_join(t[i], &r); sum += r; }
    long total = (long)N * M;
    return torn == 0 && sum == 5 * N + 15 && tl == 5 && once_n == 1 && counter == total && rcounter == total &&
           guarded == total && a8 == (signed char)total && a16 == (unsigned short)total && a32 == total &&
           a64 == (unsigned long long)total && (double)ad == (double)total && (float)af == (float)total &&
           (long double)al == (long double)total;
}
`, 1)
}
