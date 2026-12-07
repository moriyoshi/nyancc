#include "abi.h"

static int add(int a, int b) { return a + b; }
static int mul(int a, int b) { return a * b; }

struct S1 b_s1(int x) { struct S1 r; r.c = (char)(x + 1); return r; }
struct S8 b_s8(int x, int y) { struct S8 r = {x + a_s1(x).c, y * 2}; return r; }
struct S12 b_s12(int x) { struct S12 r = {x, a_s8(x, x).b, x * 3}; return r; }
struct S20 b_s20(struct S20 in, int k) {
    struct S20 r = in;
    r.t = (char)(r.t + k);
    r.a += a_ll(in.a, k, 3);
    r.b += a_dbl(in.b, 1.5f, k, 2.0);
    r.s = (short)(r.s + a_chr('a', -2, 200, -3, 60000));
    return r;
}
struct Big b_big(int x) {
    struct Big r;
    for (int i = 0; i < 50; i++) r.v[i] = x * i + a_s12(i).c;
    r.tail = a_ull(0xfffffffff0ULL, 3) + x;
    return r;
}
long long b_ll(long long x, int y, long long z) { return x * y - z + a_s8(y, y).a; }
unsigned long long b_ull(unsigned long long x, unsigned y) { return x / (y + 1) + (x >> (y & 31)); }
double b_dbl(double x, float y, int z, double w) { return x * y + z - w; }
float b_flt(float x, float y) { return x / y; }
int b_var(int n, ...) {
    va_list ap;
    va_start(ap, n);
    int s = 0;
    for (int i = 0; i < n; i++) s = s * 3 + va_arg(ap, int);
    va_end(ap);
    return s;
}
double b_vard(int n, ...) {
    va_list ap;
    va_start(ap, n);
    double s = 0;
    for (int i = 0; i < n; i++) s = s * 1.5 + va_arg(ap, double);
    va_end(ap);
    return s;
}
int b_cb(int (*f)(int, int), int a, int b) { return f(a, b) + f(b, a) * 7; }
int b_nine(int a, int b, int c, int d, int e, int f, int g, int h, int i) {
    return a + 2 * b + 3 * c + 4 * d + 5 * e + 6 * f + 7 * g + 8 * h + 9 * i + a_cb(add, a, i) + a_cb(mul, b, h);
}
char b_chr(char c, signed char s, unsigned char u, short h, unsigned short uh) { return (char)(c + s + u + h + uh); }
void b_void(int *p) { *p += 100; a_var(0); }
