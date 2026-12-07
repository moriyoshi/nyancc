#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdunwind.h>
long __nyancc_syscall(long, long, long, long, long, long);
#if defined(__ILP32__)
#define SYS_MPROTECT 125 /* i386 */
#elif defined(__NYANCC_LONG_DOUBLE_BINARY128__)
#define SYS_MPROTECT 226
#else
#define SYS_MPROTECT 10
#endif
static int mode;
static unsigned long long st = 88172645463325252ULL;
static unsigned rnd(void) { st ^= st<<13; st ^= st>>7; st ^= st<<17; return (unsigned)(st>>11); }
static int cmp(const void *a, const void *b) {
  switch (mode) {
  case 0: return 1;
  case 1: return -1;
  case 2: return 0;
  case 3: return (int)(rnd() % 3) - 1;
  case 4: return rnd() & 1 ? 1 : -1;
  default: return (int)rnd() - 0x40000000;
  }
}
int main(void) {
  char *map = aligned_alloc(4096, 4*4096);
  if (!map) return 1;
  if (__nyancc_syscall(SYS_MPROTECT, (long)map, 4096, 0, 0, 0) != 0 || __nyancc_syscall(SYS_MPROTECT, (long)map + 3*4096, 4096, 0, 0, 0) != 0) { printf("mprotect failed\n"); return 1; }
  size_t sizes[] = {1, 3, 4, 8, 13, 40, 600};
  long runs = 0;
  for (size_t si = 0; si < 7; si++) for (int flush = 0; flush < 2; flush++) for (size_t ni = 0; ni < 9; ni++) for (mode = 0; mode < 6; mode++) {
    size_t sz = sizes[si];
    size_t ns[] = {2, 3, 7, 8, 9, 16, 50, 200, 8192 / sz};
    size_t n = ns[ni];
    if (n * sz > 8192) continue;
    unsigned char *a = (unsigned char *)map + 4096 + (flush ? 8192 - n*sz : 0);
    unsigned char sum[256] = {0}, after[256] = {0};
    for (size_t i = 0; i < n*sz; i++) a[i] = (unsigned char)rnd();
    /* the multiset of elements: count the first byte of each element */
    for (size_t i = 0; i < n; i++) sum[a[i*sz]]++;
    qsort(a, n, sz, cmp);
    for (size_t i = 0; i < n; i++) after[a[i*sz]]++;
    if (memcmp(sum, after, sizeof sum)) { printf("lost an element: size %zu n %zu mode %d\n", sz, n, mode); return 1; }
    runs++;
  }
  printf("ok %ld\n", runs);
  return 0;
}
