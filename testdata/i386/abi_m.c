#include "abi.h"

static int sub(int a, int b) { return a - b; }

int run(void) {
    for (int x = -2; x < 6; x++) {
        struct S1 s1 = a_s1(x); put((unsigned char)s1.c);
        s1 = b_s1(x); put((unsigned char)s1.c);
        struct S8 s8 = a_s8(x, x * x); put((unsigned)s8.a); put((unsigned)s8.b);
        s8 = b_s8(x, x * x); put((unsigned)s8.a); put((unsigned)s8.b);
        struct S12 s12 = a_s12(x); put((unsigned)(s12.a + s12.b + s12.c));
        s12 = b_s12(x); put((unsigned)(s12.a + s12.b + s12.c));
        struct S20 in = {(char)x, x * 1000000007LL, x / 7.0, (short)(x * 3)};
        struct S20 o = a_s20(in, x); put((unsigned char)o.t); put(o.a); put(dbits(o.b)); put((unsigned short)o.s);
        o = b_s20(in, x + 1); put((unsigned char)o.t); put(o.a); put(dbits(o.b)); put((unsigned short)o.s);
        struct Big big = a_big(x); unsigned h = 0; for (int i = 0; i < 50; i++) h = h * 31 + (unsigned)big.v[i]; put(h); put(big.tail);
        big = b_big(x); h = 0; for (int i = 0; i < 50; i++) h = h * 31 + (unsigned)big.v[i]; put(h); put(big.tail);
        put(a_ll(x * 5000000000LL, x, 7)); put(b_ll(x * 5000000000LL, x, 7));
        put(a_ull(0xfedcba9876543210ULL, (unsigned)x & 15)); put(b_ull(0xfedcba9876543210ULL, (unsigned)x & 15));
        put(dbits(a_dbl(x * 1.25, 2.5f, x, 0.125))); put(dbits(b_dbl(x * 1.25, 2.5f, x, 0.125)));
        put(fbits(a_flt((float)x, 3.0f))); put(fbits(b_flt((float)x, 3.0f)));
        put((unsigned)a_var(4, x, 2, 3, 4)); put((unsigned)b_var(4, x, 2, 3, 4));
        put(dbits(a_vard(3, x * 1.0, 2.5, 3.5))); put(dbits(b_vard(3, x * 1.0, 2.5, 3.5)));
        put((unsigned)a_cb(sub, x, 5)); put((unsigned)b_cb(sub, x, 5));
        put((unsigned)a_nine(1, 2, 3, 4, 5, 6, 7, 8, x)); put((unsigned)b_nine(1, 2, 3, 4, 5, 6, 7, 8, x));
        put((unsigned char)a_chr((char)x, -1, 255, -2, 65535)); put((unsigned char)b_chr((char)x, -1, 255, -2, 65535));
        int v = x; a_void(&v); b_void(&v); put((unsigned)v);
    }
    /* A callee that removes (or leaves) a word too many corrupts the stack
       within a few calls: hundreds of thousands of struct returns must come
       back to the same stack pointer. */
    unsigned long acc = 0;
    for (int i = 0; i < 200000; i++) acc += (unsigned)a_s8(i, 1).a + (unsigned)b_s8(i, 2).b + (unsigned char)a_s1(i).c;
    put(acc);
    return 0;
}
