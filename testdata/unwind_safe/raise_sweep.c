#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdunwind.h>
unwind_tag(int) E;
static long allocs, frees;
void *malloc(size_t n) { allocs++; return calloc(1, n); }
void free(void *p) { if (p) { frees++; realloc(p, 0); } }
static size_t g_size;
static long g_calls, g_limit;
static int cmp(const void *a, const void *b) { if (++g_calls == g_limit) raise(&E, 1); return memcmp(a, b, g_size); }
static unsigned long long st = 88172645463325252ULL;
static unsigned rnd(void) { st ^= st<<13; st ^= st>>7; st ^= st<<17; return (unsigned)(st>>11); }
/* element: 4 byte unique-ish key, then the index in the next bytes for uniqueness. */
int main(void) {
  size_t sizes[] = {4, 13, 40, 600};
  size_t ns[] = {2, 5, 8, 9, 40, 300, 1000};
  long cases = 0, raised = 0;
  for (size_t si = 0; si < 4; si++) for (size_t ni = 0; ni < 7; ni++) {
    size_t sz = sizes[si], n = ns[ni]; g_size = sz;
    unsigned char *a = calloc(n, sz), *orig = calloc(n, sz), *s = calloc(n, sz);
    for (size_t i = 0; i < n; i++) { unsigned k = rnd(); for (size_t j = 0; j < 4; j++) a[i*sz+j] = k >> (24-8*j); a[i*sz+4 % sz] ^= 0; if (sz > 8) { a[i*sz+8] = i >> 8; a[i*sz+9] = i; } }
    memcpy(orig, a, n*sz);
    g_calls = 0; g_limit = 0; qsort(s, 0, sz, cmp);
    memcpy(s, orig, n*sz); qsort(s, n, sz, cmp); long total = g_calls;
    for (long lim = 1; lim <= total + 1; lim += (total > 400 ? 37 : 1)) {
      memcpy(a, orig, n*sz); g_calls = 0; g_limit = lim; long a0 = allocs, f0 = frees; int got = 0;
      try { qsort(a, n, sz, cmp); } catch (&E, int e) { got = 1; }
      if (allocs - a0 != frees - f0) { printf("LEAK size %zu n %zu lim %ld\n", sz, n, lim); return 1; }
      if (got != (lim <= total)) { printf("RAISE MISMATCH size %zu n %zu lim %ld got %d total %ld\n", sz, n, lim, got, total); return 1; }
      raised += got;
      /* a permutation: sort the result again and compare with the sorted original */
      g_limit = 0; qsort(a, n, sz, cmp);
      if (memcmp(a, s, n*sz)) { printf("NOT A PERMUTATION size %zu n %zu lim %ld\n", sz, n, lim); return 1; }
      cases++;
    }
    free(a); free(orig); free(s);
  }
  printf("ok %ld %ld allocs %ld\n", cases, raised, allocs);
  return 0;
}
