#include "prelude.h"

struct s1 { char c; };
struct s4 { int a; };
struct s8 { int a, b; };
struct s12 { int a, b, c; };
struct s16 { long long a; double b; };
struct s20 { char tag; long long a; double b; short s; };
struct big { int v[100]; long long tail; };
struct huge { char b[300]; int k; };
union u { int i; double d; char c[8]; };

static struct s1 mk1(int x) { struct s1 r; r.c = (char)x; return r; }
static struct s4 mk4(int x) { struct s4 r = {x * 2}; return r; }
static struct s8 mk8(int x, int y) { struct s8 r = {x, y}; return r; }
static struct s12 mk12(int x) { struct s12 r = {x, x + 1, x + 2}; return r; }
static struct s16 mk16(long long a, double b) { struct s16 r = {a, b}; return r; }
static struct s20 mk20(int x) { struct s20 r = {(char)x, x * 1000000007LL, x / 3.0, (short)(x * 7)}; return r; }
static struct big mkbig(int x) { struct big r; for (int i = 0; i < 100; i++) r.v[i] = x * i; r.tail = x * 4000000000LL; return r; }
static struct huge mkhuge(int x) { struct huge r; for (int i = 0; i < 300; i++) r.b[i] = (char)(i + x); r.k = x; return r; }
static struct s16 pass16(struct s16 a) { a.a += 1; a.b *= 2; return a; }
static struct s20 chain(struct s20 a, struct s20 b) { struct s20 r = a; r.a += b.a; r.b += b.b; r.s = (short)(r.s + b.s); return r; }
static int sum_big(struct big b) { int s = 0; for (int i = 0; i < 100; i++) s += b.v[i]; return s + (int)b.tail; }
static union u mku(int x) { union u r; r.d = x * 0.5; return r; }

int run(void) {
    for (int x = -3; x < 9; x++) {
        struct s1 a = mk1(x);
        put((unsigned char)a.c);
        struct s4 b = mk4(x);
        put((unsigned)b.a);
        struct s8 c = mk8(x, x * x);
        put((unsigned)c.a); put((unsigned)c.b);
        struct s12 d = mk12(x);
        put((unsigned)(d.a + d.b + d.c));
        struct s16 e = mk16(x * 3000000000LL, x * 1.25);
        put(e.a); put(dbits(e.b));
        struct s16 e2 = pass16(e);
        put(e2.a); put(dbits(e2.b));
        struct s20 f = mk20(x);
        struct s20 g = chain(f, mk20(x + 1));
        put((unsigned char)g.tag); put(g.a); put(dbits(g.b)); put((unsigned short)g.s);
        struct big h = mkbig(x);
        put((unsigned)sum_big(h));
        struct huge k = mkhuge(x);
        unsigned s = 0;
        for (int i = 0; i < 300; i++) s = s * 31 + (unsigned char)k.b[i];
        put(s); put((unsigned)k.k);
        union u w = mku(x);
        put(dbits(w.d));
        struct s20 arr[3];
        arr[0] = f; arr[1] = g; arr[2] = arr[0];
        put(arr[1].a - arr[2].a);
        put(sizeof(struct s20)); put(sizeof(struct big)); put(sizeof(struct s16));
        put((unsigned long)&((struct s20 *)0)->a); put((unsigned long)&((struct s20 *)0)->s);
    }
    return 0;
}
