#include "prelude.h"

/* Freestanding single-thread TLS: the kernel gives no thread pointer, the
   startup code of nyancc builds the block from PT_TLS and sets %gs.
   No gcc oracle (a gcc -static -nostdlib program has no TLS setup): the
   expected output is in cmd/nyancc/i386_linux_test.go. */
_Thread_local int a = 0x11223344;
_Thread_local int b[3] = {1, 2, 3};
_Thread_local int c;
_Thread_local char d[5];
_Thread_local long long w = 0x0123456789abcdefLL;
_Thread_local long double ld = 2.5L;
struct R { char tag; short s; int *p; };
_Thread_local struct R r = {'t', -2, 0};
_Alignas(64) _Thread_local char al[3] = {7, 8, 9};
_Thread_local double dd = 0.5;

static int counter(void) { static _Thread_local int n = 40; return ++n; }

int run(void) {
    put(a);
    put(b[0] + b[1] * 10 + b[2] * 100);
    put(c);
    put(d[0] | d[4]);
    put(w);
    put((unsigned long long)(ld * 2));
    put(r.tag);
    put((unsigned short)r.s);
    put((unsigned long)&al & 63);
    put(al[0] + al[1] + al[2]);
    a += 1; c = 5; d[4] = 9; w >>= 4; r.p = &c; *r.p += 1;
    put(a);
    put(c);
    put(d[4]);
    put(w);
    put(r.p == &c);
    put(counter());
    put(counter());
    put(dbits(dd * 4));
    return 3;
}
