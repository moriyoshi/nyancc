/* Shared prologue of the 386 differential programs. Each program defines
   int run(void) and prints values with put(); the output of the nyancc and
   the gcc -m32 builds must be identical. __nyancc_syscall is nyancc's raw
   system call; the gcc build links sys.c, which implements it with int $0x80. */
#include <stddef.h>
#include <stdint.h>
#include <stdarg.h>

long __nyancc_syscall(long, long, long, long, long, long);

static void out(const char *s, int n) { __nyancc_syscall(4, 1, (long)s, n, 0, 0); }

static void put(unsigned long long v) {
    char b[17];
    int i = 16;
    b[16] = '\n';
    do {
        b[--i] = "0123456789abcdef"[v & 15];
        v >>= 4;
    } while (v);
    out(b + i, 17 - i);
}

static unsigned long long dbits(double d) {
    union { double d; unsigned long long u; } x;
    x.d = d;
    return x.u;
}

static unsigned fbits(float f) {
    union { float f; unsigned u; } x;
    x.f = f;
    return x.u;
}

int run(void);
