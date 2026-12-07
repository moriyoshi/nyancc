#include "prelude.h"

static double dadd(double a, double b) { return a + b; }
static double dsub(double a, double b) { return a - b; }
static double dmul(double a, double b) { return a * b; }
static double ddiv(double a, double b) { return a / b; }
static float fadd(float a, float b) { return a + b; }
static float fmul(float a, float b) { return a * b; }
static float fdiv(float a, float b) { return a / b; }
static double neg(double a) { return -a; }
static int dcmp(double a, double b) { return (a < b) + 2 * (a <= b) + 4 * (a > b) + 8 * (a >= b) + 16 * (a == b) + 32 * (a != b); }
static int fcmp(float a, float b) { return (a < b) + 2 * (a <= b) + 4 * (a > b) + 8 * (a >= b) + 16 * (a == b) + 32 * (a != b); }
static int d2i(double d) { return (int)d; }
static unsigned d2u(double d) { return (unsigned)d; }
static long long d2l(double d) { return (long long)d; }
static unsigned long long d2ul(double d) { return (unsigned long long)d; }
static double i2d(int i) { return i; }
static double u2d(unsigned u) { return u; }
static double l2d(long long l) { return l; }
static double ul2d(unsigned long long l) { return l; }
static float i2f(int i) { return i; }
static float l2f(long long l) { return l; }
static float d2f(double d) { return (float)d; }
static double f2d(float f) { return f; }
static double mix(int a, double b, long long c, float d, char e, double f) { return a + b * c - d + e / f; }
static float fmix(float a, int b, float c) { return a * b + c; }
static double poly(double x) { double r = 0; for (int i = 0; i < 6; i++) r = r * x + (i + 1); return r; }
static double sel(int c, double a, double b) { return c ? a : b; }

int run(void) {
    static const double vals[] = {0.0, 1.0, -1.0, 0.5, 2.5, -2.5, 3.14159265358979, 1e10, -1e10, 1e-10, 123456.789, 4294967295.0, 4294967296.0, 2147483647.0,
        -2147483648.0, 9007199254740993.0, 1e18, 1.5e19, 255.99, -0.25, 65536.0, 0.1};
    int n = sizeof vals / sizeof vals[0];
    for (int i = 0; i < n; i++) {
        for (int j = 0; j < n; j++) {
            double a = vals[i], b = vals[j];
            put(dbits(dadd(a, b)));
            put(dbits(dsub(a, b)));
            put(dbits(dmul(a, b)));
            if (b != 0) put(dbits(ddiv(a, b)));
            put(dcmp(a, b));
            put(fcmp((float)a, (float)b));
            put(fbits(fadd((float)a, (float)b)));
            put(fbits(fmul((float)a, (float)b)));
            if ((float)b != 0) put(fbits(fdiv((float)a, (float)b)));
        }
        double a = vals[i];
        put(dbits(neg(a)));
        if (a > -2147483649.0 && a < 2147483648.0) put((unsigned)d2i(a));
        if (a > -1.0 && a < 4294967296.0) put(d2u(a));
        if (a > -9.2e18 && a < 9.2e18) put(d2l(a));
        if (a > -1.0 && a < 1.8e19) put(d2ul(a));
        put(fbits(d2f(a)));
        put(dbits(f2d(d2f(a))));
        put(dbits(poly(a)));
        put(dbits(sel(i & 1, a, -a)));
    }
    static const int is[] = {0, 1, -1, 123456789, -123456789, 2147483647, (int)0x80000000};
    for (int i = 0; i < 7; i++) {
        put(dbits(i2d(is[i])));
        put(dbits(u2d((unsigned)is[i])));
        put(dbits(l2d(is[i] * 3000000000LL)));
        put(dbits(ul2d((unsigned long long)is[i] * 5)));
        put(fbits(i2f(is[i])));
        put(fbits(l2f(is[i] * 3000000000LL)));
        put(dbits(mix(is[i], 1.5, is[i], 2.5f, 7, 4.0)));
        put(fbits(fmix(1.5f, is[i], -0.5f)));
    }
    return 0;
}
