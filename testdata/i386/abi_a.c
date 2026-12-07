#include "abi.h"

static int add(int a, int b) { return a + b; }
static int mul(int a, int b) { return a * b; }

struct S1 a_s1(int x) { struct S1 r; r.c = (char)(x + 1); return r; }
struct S8 a_s8(int x, int y) { struct S8 r = {x + b_s1(x).c, y * 2}; return r; }
struct S12 a_s12(int x) { struct S12 r = {x, b_s8(x, x).b, x * 3}; return r; }
struct S20 a_s20(struct S20 in, int k) {
    struct S20 r = in;
    r.t = (char)(r.t + k);
    r.a += b_ll(in.a, k, 3);
    r.b += b_dbl(in.b, 1.5f, k, 2.0);
    r.s = (short)(r.s + b_chr('a', -2, 200, -3, 60000));
    return r;
}
struct Big a_big(int x) {
    struct Big r;
    for (int i = 0; i < 50; i++) r.v[i] = x * i + b_s12(i).c;
    r.tail = b_ull(0xfffffffff0ULL, 3) + x;
    return r;
}
long long a_ll(long long x, int y, long long z) { return x * y - z + b_s8(y, y).a; }
unsigned long long a_ull(unsigned long long x, unsigned y) { return x / (y + 1) + (x >> (y & 31)); }
double a_dbl(double x, float y, int z, double w) { return x * y + z - w; }
float a_flt(float x, float y) { return x / y; }
int a_var(int n, ...) {
    va_list ap;
    va_start(ap, n);
    int s = 0;
    for (int i = 0; i < n; i++) s = s * 3 + va_arg(ap, int);
    va_end(ap);
    return s;
}
double a_vard(int n, ...) {
    va_list ap;
    va_start(ap, n);
    double s = 0;
    for (int i = 0; i < n; i++) s = s * 1.5 + va_arg(ap, double);
    va_end(ap);
    return s;
}
int a_cb(int (*f)(int, int), int a, int b) { return f(a, b) + f(b, a) * 7; }
int a_nine(int a, int b, int c, int d, int e, int f, int g, int h, int i) {
    return a + 2 * b + 3 * c + 4 * d + 5 * e + 6 * f + 7 * g + 8 * h + 9 * i + b_cb(add, a, i) + b_cb(mul, b, h);
}
char a_chr(char c, signed char s, unsigned char u, short h, unsigned short uh) { return (char)(c + s + u + h + uh); }
void a_void(int *p) { *p += 100; b_var(0); }
