#include "prelude.h"

static int sdiv(int a, int b) { return a / b; }
static int smod(int a, int b) { return a % b; }
static unsigned udiv(unsigned a, unsigned b) { return a / b; }
static unsigned umod(unsigned a, unsigned b) { return a % b; }
static int shl(int a, int n) { return a << n; }
static int sar(int a, int n) { return a >> n; }
static unsigned shr(unsigned a, int n) { return a >> n; }
static signed char sc(int x) { return (signed char)x; }
static unsigned char uc(int x) { return (unsigned char)x; }
static short ss(int x) { return (short)x; }
static unsigned short us(int x) { return (unsigned short)x; }
static int cmp(int a, int b) { return (a < b) + 2 * (a <= b) + 4 * (a > b) + 8 * (a >= b) + 16 * (a == b) + 32 * (a != b); }
static int ucmp(unsigned a, unsigned b) { return (a < b) + 2 * (a <= b) + 4 * (a > b) + 8 * (a >= b); }
static int fact(int n) { return n <= 1 ? 1 : n * fact(n - 1); }
static int fib(int n) { int a = 0, b = 1; while (n-- > 0) { int t = a + b; a = b; b = t; } return a; }
static int sw(int x) {
    switch (x) {
    case 0: return 10;
    case 1: return 11;
    case 2: return 12;
    case 3: return 13;
    case 5: return 15;
    case 100: return 110;
    case -7: return -17;
    default: return -1;
    }
}
static int sparse(int x) {
    switch (x) {
    case 1: return 1;
    case 1000: return 2;
    case 100000: return 3;
    case -100000: return 4;
    }
    return 0;
}

int run(void) {
    static const int vals[] = {0, 1, -1, 2, 7, -7, 100, -100, 65535, -65536, 0x7fffffff, (int)0x80000000, 123456789, -987654321};
    int n = sizeof vals / sizeof vals[0];
    for (int i = 0; i < n; i++) {
        for (int j = 0; j < n; j++) {
            int a = vals[i], b = vals[j];
            put((unsigned)(a + b));
            put((unsigned)(a - b));
            put((unsigned)(a * b));
            put((unsigned)(a & b));
            put((unsigned)(a | b));
            put((unsigned)(a ^ b));
            put(cmp(a, b));
            put(ucmp(a, b));
            if (b != 0 && !(a == (int)0x80000000 && b == -1)) {
                put((unsigned)sdiv(a, b));
                put((unsigned)smod(a, b));
                put(udiv(a, b));
                put(umod(a, b));
            }
        }
        int a = vals[i];
        put((unsigned)-a);
        put((unsigned)~a);
        put(!a);
        for (int s = 0; s < 32; s += 5) {
            put((unsigned)shl(a, s));
            put((unsigned)sar(a, s));
            put(shr(a, s));
        }
        put((unsigned)sc(a));
        put(uc(a));
        put((unsigned)ss(a));
        put(us(a));
    }
    for (int i = 0; i < 12; i++) put(fact(i));
    for (int i = 0; i < 20; i++) put(fib(i));
    for (int i = -9; i < 9; i++) put((unsigned)sw(i));
    put((unsigned)sw(100));
    int ks[] = {1, 1000, 100000, -100000, 5, 0};
    for (int i = 0; i < 6; i++) put(sparse(ks[i]));
    return 0;
}
