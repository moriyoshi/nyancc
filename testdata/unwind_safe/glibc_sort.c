#include <stdlib.h>
void glibc_sort(void *b, size_t n, size_t s, int (*c)(const void *, const void *)) { qsort(b, n, s, c); }
