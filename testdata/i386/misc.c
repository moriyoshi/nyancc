#include "prelude.h"
#include <stdbool.h>

typedef struct { short a; char b; long long c; float d; double e; char f[3]; } Mix;
typedef union { unsigned u; float f; unsigned char b[4]; short s[2]; } Pun;
struct tiny { char c; };
struct pt { int x, y; };
struct line { struct pt a, b; const char *label; };

static int pool[64];
static int top;
static int *alloc_int(int v) { pool[top] = v; return &pool[top++]; }

static void isort(int *a, int n, int (*cmp)(const void *, const void *)) {
    for (int i = 1; i < n; i++) {
        int v = a[i], j = i - 1;
        while (j >= 0 && cmp(&a[j], &v) > 0) { a[j + 1] = a[j]; j--; }
        a[j + 1] = v;
    }
}
static int cmp_int(const void *x, const void *y) { return *(const int *)x - *(const int *)y; }
static int cmp_rev(const void *x, const void *y) { return *(const int *)y - *(const int *)x; }

static unsigned sieve(int n) {
    static unsigned char composite[1000];
    unsigned count = 0;
    for (int i = 2; i < n; i++) {
        if (!composite[i]) { count++; for (int j = 2 * i; j < n; j += i) composite[j] = 1; }
    }
    return count;
}
static int ack(int m, int n) { return m == 0 ? n + 1 : n == 0 ? ack(m - 1, 1) : ack(m - 1, ack(m, n - 1)); }
static double dot(const double *a, const double *b, int n) { double s = 0; for (int i = 0; i < n; i++) s += a[i] * b[i]; return s; }
static void matmul(const double a[3][3], const double b[3][3], double c[3][3]) {
    for (int i = 0; i < 3; i++) for (int j = 0; j < 3; j++) { c[i][j] = 0; for (int k = 0; k < 3; k++) c[i][j] += a[i][k] * b[k][j]; }
}
static unsigned crc(const unsigned char *p, int n) {
    unsigned c = 0xffffffffu;
    while (n--) { c ^= *p++; for (int k = 0; k < 8; k++) c = (c >> 1) ^ (0xedb88320u & -(c & 1)); }
    return ~c;
}
static unsigned long long fnv(const char *s) { unsigned long long h = 0xcbf29ce484222325ULL; while (*s) { h ^= (unsigned char)*s++; h *= 0x100000001b3ULL; } return h; }
static int state(const char *s) {
    int st = 0, count = 0;
    for (; *s; s++) {
        switch (st) {
        case 0: st = (*s == 'a') ? 1 : 0; break;
        case 1: st = (*s == 'b') ? 2 : (*s == 'a' ? 1 : 0); break;
        case 2: if (*s == 'c') { count++; st = 0; } else st = (*s == 'a') ? 1 : 0; break;
        }
    }
    return count;
}
static int itoa10(char *buf, long long v) {
    char tmp[24]; int n = 0, neg = v < 0; unsigned long long u = neg ? -(unsigned long long)v : (unsigned long long)v;
    do { tmp[n++] = (char)('0' + u % 10); u /= 10; } while (u);
    int len = 0; if (neg) buf[len++] = '-';
    while (n) buf[len++] = tmp[--n];
    buf[len] = 0; return len;
}
static int bits(unsigned long long x) { int n = 0; while (x) { n += (int)(x & 1); x >>= 1; } return n; }
static bool flags(int a, int b) { return (a && b) || (!a && !b) ? true : false; }
static int shortcircuit(int *p, int *calls) { return (p && ++*calls && *p > 3) + 2 * (!p || (*calls += 10, *p < 0)); }

int run(void) {
    int a[10] = {9, 3, 7, 1, 8, 2, 6, 4, 5, 0};
    isort(a, 10, cmp_int);
    for (int i = 0; i < 10; i++) put((unsigned)a[i]);
    isort(a, 10, cmp_rev);
    for (int i = 0; i < 10; i++) put((unsigned)a[i]);
    put(sieve(1000)); put((unsigned)ack(2, 3)); put((unsigned)ack(3, 3));
    double x[4] = {1, 2, 3, 4.5}, y[4] = {0.5, -1, 2, 8};
    put(dbits(dot(x, y, 4)));
    double m1[3][3] = {{1, 2, 3}, {4, 5, 6}, {7, 8, 9}}, m2[3][3] = {{9, 8, 7}, {6, 5, 4}, {3, 2, 1}}, m3[3][3];
    matmul(m1, m2, m3);
    for (int i = 0; i < 3; i++) for (int j = 0; j < 3; j++) put(dbits(m3[i][j]));
    unsigned char data[100];
    for (int i = 0; i < 100; i++) data[i] = (unsigned char)(i * 7 + 3);
    put(crc(data, 100));
    put(fnv("hello")); put(fnv(""));
    put((unsigned)state("xabcabcaabcabx")); put((unsigned)state("ababab"));
    char buf[32];
    static const long long nums[] = {0, 7, -7, 123456789012345LL, -9223372036854775807LL - 1, 1000000};
    for (int i = 0; i < 6; i++) { int n = itoa10(buf, nums[i]); put((unsigned)n); unsigned h = 0; for (int k = 0; k < n; k++) h = h * 131 + (unsigned char)buf[k]; put(h); }
    put((unsigned)bits(0xffffffffffffffffULL)); put((unsigned)bits(0x8000000000000001ULL));
    put(flags(1, 1) + 2 * flags(0, 0) + 4 * flags(1, 0));
    int calls = 0, five = 5, neg = -2;
    put((unsigned)shortcircuit(&five, &calls)); put((unsigned)shortcircuit(0, &calls)); put((unsigned)shortcircuit(&neg, &calls)); put((unsigned)calls);
    Mix mx = {-3, 'q', 0x1234567890LL, 2.5f, -1e100, {1, 2, 3}};
    put((unsigned short)mx.a); put((unsigned char)mx.b); put(mx.c); put(fbits(mx.d)); put(dbits(mx.e)); put((unsigned)(mx.f[0] + mx.f[1] + mx.f[2]));
    put(sizeof(Mix)); put((unsigned long)&((Mix *)0)->c); put((unsigned long)&((Mix *)0)->d); put((unsigned long)&((Mix *)0)->e); put((unsigned long)&((Mix *)0)->f);
    Mix copy = mx; copy.c += 1; put(copy.c - mx.c);
    Pun p; p.f = 1.0f; put(p.u); p.u = 0x40490fdb; put(fbits(p.f)); put(p.b[0]); put(p.b[3]); put((unsigned short)p.s[1]);
    struct line ln = {{1, 2}, {30, 40}, "diag"};
    put((unsigned)(ln.b.x - ln.a.x + ln.b.y - ln.a.y)); put((unsigned char)ln.label[2]);
    struct line *lp = &ln; lp->a.x = 100; put((unsigned)(lp->a.x + (*lp).b.y));
    struct pt pts[3] = {{1, 2}, {3, 4}, {5, 6}};
    struct pt *pp = pts + 2; put((unsigned)(pp->y + (pp - pts) * 100)); put((unsigned)((pts + 3) - pts));
    int *ip = alloc_int(10), *jp = alloc_int(20); put((unsigned)(jp - ip)); put(ip < jp); put((unsigned)(*ip + *jp));
    short sh[5] = {1, 2, 3, 4, 5}; short *sp = &sh[4]; put((unsigned)(*(sp - 3) + (sp - sh)));
    long long ll[3] = {1, 2, 3}; long long *lq = ll + 2; put((unsigned)(lq - ll)); put(*(lq - 1));
    double db[3] = {1.5, 2.5, 3.5}; double *dq = &db[1]; put(dbits(dq[-1] + dq[1]));
    char ch = (char)200; put((unsigned)(int)ch); put((unsigned)(unsigned char)ch); put((unsigned)(ch < 0));
    unsigned u = 4000000000u; long long sl = -1; put(u > sl); put((unsigned)(u > (int)sl)); put((long long)u + sl);
    int sh1 = 33; put(1ULL << sh1); put((unsigned long long)(-1LL >> sh1)); put((unsigned)(1u << (sh1 - 2)));
    bool bb = 5; put(bb); bb = 0; put(bb); put((bool)0.5); put((bool)0.0);
    put((unsigned)(int)-3.99); put((unsigned)(int)3.99); put((unsigned)(unsigned char)200.7);
    int cnt = 0; do { cnt += 3; } while (cnt < 10); put((unsigned)cnt);
    int g = 0; for (int i = 0; i < 20; i++) { if (i % 3 == 0) continue; if (i > 15) break; g += i; } put((unsigned)g);
    put((unsigned)(1, 2, 3));
    put((unsigned)((struct pt){7, 8}).y); put((unsigned)((int[]){4, 5, 6})[1]);
    struct pt des = {.y = 9, .x = 8}; put((unsigned)(des.x * 10 + des.y));
    int arr2[5] = {[1] = 10, [3] = 30}; put((unsigned)(arr2[0] + arr2[1] + arr2[2] + arr2[3] + arr2[4]));
    return 0;
}
