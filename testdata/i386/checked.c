#include "prelude.h"
#if __has_include(<stdckdint.h>)
#include <stdckdint.h>
#else
/* gcc 13 has no <stdckdint.h>: the same operations as its built-ins. */
#define ckd_add(r, a, b) __builtin_add_overflow(a, b, r)
#define ckd_sub(r, a, b) __builtin_sub_overflow(a, b, r)
#define ckd_mul(r, a, b) __builtin_mul_overflow(a, b, r)
#endif

int run(void) {
    static const int vals[] = {0, 1, -1, 2147483647, (int)0x80000000, 46341, -46341, 65536, 100000, -100000};
    for (int i = 0; i < 10; i++)
        for (int j = 0; j < 10; j++) {
            int a = vals[i], b = vals[j], r;
            put(ckd_add(&r, a, b)); put((unsigned)r);
            put(ckd_sub(&r, a, b)); put((unsigned)r);
            put(ckd_mul(&r, a, b)); put((unsigned)r);
            unsigned ur;
            put(ckd_add(&ur, (unsigned)a, (unsigned)b)); put(ur);
            put(ckd_mul(&ur, (unsigned)a, (unsigned)b)); put(ur);
            put(ckd_sub(&ur, a, b)); put(ur);
            long long lr;
            put(ckd_mul(&lr, (long long)a * 40000, (long long)b * 40000)); put((unsigned long long)lr);
            put(ckd_add(&lr, (long long)a << 31, (long long)b << 31)); put((unsigned long long)lr);
            short sr;
            put(ckd_add(&sr, a, b)); put((unsigned short)sr);
        }
    return 0;
}
