#include "prelude.h"

/* long double in a freestanding program: bits of every result are printed. */
typedef long double ld;

static void putld(ld x) {
    union { ld x; unsigned char b[12]; } u;
    for (int i = 0; i < 12; i++) u.b[i] = 0;
    u.x = x;
    unsigned long long lo = 0;
    for (int i = 7; i >= 0; i--) lo = lo << 8 | u.b[i];
    put(lo);
    put(u.b[8] | u.b[9] << 8);
}

static ld g_init = 1.25L;
static ld g_table[] = {0.5L, -3.75L, 1e300L, 1e-300L, 7};
static struct { char c; ld x; short s; } g_rec = {'z', 2.5L, 3};
static ld g_zero;

static ld add(ld a, ld b) { return a + b; }
static ld sub(ld a, ld b) { return a - b; }
static ld mul(ld a, ld b) { return a * b; }
static ld div_(ld a, ld b) { return a / b; }
static ld neg(ld a) { return -a; }
static int cmp(ld a, ld b) { return (a < b) + 2 * (a <= b) + 4 * (a > b) + 8 * (a >= b) + 16 * (a == b) + 32 * (a != b); }
static ld sel(int c, ld a, ld b) { return c ? a : b; }
static ld sum(int n, ...) {
    va_list ap;
    va_start(ap, n);
    ld t = 0;
    for (int i = 0; i < n; i++) t += va_arg(ap, ld);
    va_end(ap);
    return t;
}
static ld poly(ld x) { ld r = 0; for (int i = 0; i < 8; i++) r = r * x + (i + 1); return r; }

int run(void) {
    static const ld vals[] = {0.0L, -0.0L, 1.0L, -1.0L, 0.5L, 2.5L, 3.14159265358979323846L, 1e300L, -1e-300L, 1e4000L, 1e-4000L,
        4294967295.0L, 9223372036854775807.0L, 18446744073709551615.0L, 0.1L};
    int n = sizeof vals / sizeof vals[0];
    for (int i = 0; i < n; i++) {
        for (int j = 0; j < n; j++) {
            ld a = vals[i], b = vals[j];
            putld(add(a, b));
            putld(sub(a, b));
            putld(mul(a, b));
            if (b != 0) putld(div_(a, b));
            put(cmp(a, b));
        }
        ld a = vals[i];
        putld(neg(a));
        putld(poly(a));
        putld(sel(i & 1, a, g_init));
        put((long long)(a > -9e18L && a < 9e18L ? (long long)a : 0));
        put((unsigned long long)(a > 0 && a < 1.8e19L ? (unsigned long long)a : 0));
        put((unsigned)(a > 0 && a < 4e9L ? (unsigned)a : 0));
        put((int)(a > -2e9L && a < 2e9L ? (int)a : 0));
        put(dbits((double)a));
        put(fbits((float)a));
        putld((ld)(i - 5));
        putld((ld)(unsigned)(i * 300000000u));
        putld((ld)(long long)(i * -1000000007LL * 1000000007LL));
        putld((ld)(unsigned long long)(i * 1000000007ULL * 1000000007ULL * 1000000ULL));
        putld((ld)(double)i / 7);
        putld((ld)(float)i / 7);
    }
    putld(g_init);
    for (int i = 0; i < 5; i++) putld(g_table[i] * 2);
    put(g_rec.c);
    putld(g_rec.x);
    put(g_rec.s);
    putld(g_zero);
    g_zero += 3;
    g_init *= g_zero;
    putld(g_init);
    putld(sum(5, 1.0L, 2.0L, 0.5L, 1e-3L, 1e3L));
    put(sizeof(ld) * 100 + _Alignof(ld) * 10 + (unsigned long)&((struct { char c; ld x; } *)0)->x);
    return 0;
}
