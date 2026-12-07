#include <string.h>

/* Volatile stores preserve the explicit clearing semantics. */
void *memset_explicit(void *s, int c, size_t n) {
    volatile unsigned char *p = s;
    while (n != 0) {
        *p++ = (unsigned char)c;
        --n;
    }
    return s;
}
