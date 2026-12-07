/* The unwind chain on 386 (cleanup attribute, defer, try, raise, catch, VLAs
   and alloca released on the way): the program prints through put(). It is
   compared with the same source built by nyancc for arm64 or amd64 (the
   output does not depend on the word size). Freestanding and hosted. */
#include <stdunwind.h>

unwind_tag(int) E;
unwind_tag(void) V;
struct P { int line; char msg[12]; };
unwind_tag(struct P) PE;

static unsigned trace;
static void ev(unsigned d) { trace = trace * 10 + d; }
static void rel(int *p) { ev((unsigned)*p); }
static void relv(int *p) { ev((unsigned)*p + 5); }

static int leaf(int n) {
    int a __attribute__((cleanup(rel))) = n;
    if (n >= 3) raise(&E, n * 100);
    return n;
}

static int middle(int n) {
    int b __attribute__((cleanup(relv))) = n;
    int v[n + 20];
    char *p = __builtin_alloca(700);
    v[0] = n; p[0] = 1;
    int r = leaf(n);
    return r + v[0] + p[0];
}

static int top(int n) {
    int c __attribute__((cleanup(rel))) = 9;
    return middle(n) + c;
}

static int deferred(int n) {
    ev(1);
    [[nyancc::defer]] ev(2);
    if (n) return 3;
    [[nyancc::defer]] ev(4);
    return 5;
}

static int nested(int n) {
    int r = 0;
    try {
        try {
            if (n == 1) raise(&E, 11);
            if (n == 2) raise(&PE, (struct P){7, "seven"});
            if (n == 3) raise(&V);
            r = 1;
        } catch (&E, int v) {
            r = v + 1;
            reraise;
        }
    } catch (&PE, struct P p) {
        r = p.line * 1000 + p.msg[0];
    } catch (&V, unwind_none) {
        r = -3;
    } catch (&E, int v) {
        r = v * 2;
    }
    return r;
}

static int loops(void) {
    int s = 0;
    for (int i = 0; i < 6; i++) {
        try {
            if (i == 2) continue;
            if (i == 4) raise(&E, i);
            if (i == 5) break;
            s += i;
        } catch (&E, int v) {
            s += 100 * v;
        }
    }
    return s;
}

static int deep(int n) {
    int guard __attribute__((cleanup(rel))) = n % 7;
    if (n == 0) raise(&E, 77);
    return deep(n - 1) + 1;
}

#ifndef UNWIND_NO_QSORT /* a freestanding program has no qsort */
static int compare_raise(const void *a, const void *b) {
    if (*(const int *)a == 3) raise(&E, 33);
    return *(const int *)a - *(const int *)b;
}
#endif

int run(void) {
    for (int n = 1; n <= 4; n++) {
        trace = 0;
        int r = -1, caught = 0;
        try { r = top(n); } catch (&E, int v) { caught = v; }
        put(trace); put((unsigned)r); put((unsigned)caught);
    }
    trace = 0; put((unsigned)deferred(1)); put(trace);
    trace = 0; put((unsigned)deferred(0)); put(trace);
    for (int n = 0; n <= 4; n++) put((unsigned)nested(n));
    put((unsigned)loops());
    trace = 0;
    int dv = 0;
    try { deep(30); } catch (&E, int v) { dv = v; }
    put(trace); put((unsigned)dv);
#ifndef UNWIND_NO_QSORT
    int arr[8] = {5, 3, 8, 1, 9, 2, 7, 3};
    int got = 0;
    try { qsort(arr, 8, sizeof arr[0], compare_raise); } catch (&E, int v) { got = v; }
    put((unsigned)got);
    int sum = 0;
    for (int i = 0; i < 8; i++) sum += arr[i];
    put((unsigned)sum);
#endif
    return 0;
}
