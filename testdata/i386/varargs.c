#include "prelude.h"

struct pair { int a; long long b; };

static int sumi(int n, ...) {
    va_list ap;
    va_start(ap, n);
    int s = 0;
    for (int i = 0; i < n; i++) s += va_arg(ap, int) * (i + 1);
    va_end(ap);
    return s;
}

static double sumd(int n, ...) {
    va_list ap;
    va_start(ap, n);
    double s = 0;
    for (int i = 0; i < n; i++) s += va_arg(ap, double);
    va_end(ap);
    return s;
}

static long long mixed(const char *fmt, ...) {
    va_list ap;
    va_start(ap, fmt);
    long long acc = 0;
    for (; *fmt; fmt++) {
        switch (*fmt) {
        case 'i': acc = acc * 3 + va_arg(ap, int); break;
        case 'l': acc = acc * 5 + va_arg(ap, long long); break;
        case 'd': acc = acc + (long long)(va_arg(ap, double) * 16); break;
        case 'p': acc = acc + (long long)(unsigned long)va_arg(ap, void *); break;
        case 's': { struct pair p = va_arg(ap, struct pair); acc = acc * 7 + p.a + p.b; break; }
        case 'c': acc = acc * 11 + va_arg(ap, int); break;
        }
    }
    va_end(ap);
    return acc;
}

static int vsum(int n, va_list ap) {
    int s = 0;
    for (int i = 0; i < n; i++) s += va_arg(ap, int);
    return s;
}

static int wrap(int n, ...) {
    va_list ap, ap2;
    va_start(ap, n);
    va_copy(ap2, ap);
    int a = vsum(n, ap);
    int b = vsum(n, ap2);
    va_end(ap);
    va_end(ap2);
    return a * 1000 + b;
}

static int many(int a, int b, int c, int d, int e, int f, int g, int h, int i, int j, int k, int l) {
    return a + 2 * b + 3 * c + 4 * d + 5 * e + 6 * f + 7 * g + 8 * h + 9 * i + 10 * j + 11 * k + 12 * l;
}

static int manyv(int n, ...) {
    va_list ap;
    va_start(ap, n);
    int s = 0;
    for (int i = 0; i < n; i++) s ^= va_arg(ap, int) + i;
    va_end(ap);
    return s;
}

int run(void) {
    put((unsigned)sumi(0));
    put((unsigned)sumi(1, 5));
    put((unsigned)sumi(3, 10, 20, 30));
    put((unsigned)sumi(10, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10));
    put(dbits(sumd(3, 1.5, 2.5, -4.25)));
    put(dbits(sumd(2, 1.5f, -2.25f)));
    put(dbits(sumd(5, 0.1, 0.2, 0.3, 0.4, 0.5)));
    struct pair p = {7, 0x123456789LL};
    int x = 5;
    put((unsigned long long)mixed("ilcdsp", 3, 4LL << 33, (int)(unsigned char)0x7a, 2.5, p, &x) - (unsigned long long)(unsigned long)&x);
    put((unsigned long long)mixed("iiilll", 1, 2, 3, 100000000000LL, -5LL, 7LL));
    put((unsigned)wrap(4, 1, 2, 3, 4));
    put((unsigned)many(1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12));
    put((unsigned)manyv(12, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12));
    return 0;
}
