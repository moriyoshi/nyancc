#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdunwind.h>
void glibc_sort(void *b, size_t n, size_t s, int (*c)(const void *, const void *));
static size_t g_size;
static int cmp(const void *a, const void *b) { return memcmp(a, b, g_size); }
static unsigned long long st = 88172645463325252ULL;
static unsigned rnd(void) { st ^= st<<13; st ^= st>>7; st ^= st<<17; return (unsigned)(st>>11); }
static const char *pname[] = {"random", "sorted", "reverse", "equal", "dups", "organ", "sawtooth", "fewbytes"};
static void fill(unsigned char *p, size_t n, size_t sz, int pat) {
  for (size_t i = 0; i < n; i++) {
    unsigned key;
    switch (pat) {
    case 0: key = rnd(); break;
    case 1: key = (unsigned)i; break;
    case 2: key = (unsigned)(n - i); break;
    case 3: key = 7; break;
    case 4: key = rnd() % 5; break;
    case 5: key = (unsigned)(i < n/2 ? i : n - i); break;
    case 6: key = (unsigned)(i % 17); break;
    default: key = rnd() & 3; break;
    }
    /* big-endian key so memcmp orders by key; the rest is a function of the key */
    for (size_t j = 0; j < sz; j++) {
      unsigned v = j < 4 ? (key >> (24 - 8*j)) & 255 : (key * 2654435761u + (unsigned)j * 40503u) >> 7 & 255;
      p[i*sz + j] = (unsigned char)(pat == 0 && j >= 4 ? rnd() : v);
    }
    if (pat == 7) for (size_t j = 0; j < sz && j < 1; j++) p[i*sz+j] &= 3;
  }
}
int main(void) {
  size_t sizes[] = {1,2,3,4,5,7,8,9,12,13,16,24,31,32,33,48,64,100,127,128,255,257,1000,4096};
  size_t counts[] = {0,1,2,3,5,7,8,9,15,16,17,100,1000,12345};
  long checked = 0;
  for (size_t si = 0; si < sizeof sizes/sizeof *sizes; si++) {
    size_t sz = sizes[si]; g_size = sz;
    for (size_t ci = 0; ci < sizeof counts/sizeof *counts; ci++) {
      size_t n = counts[ci];
      if (n * sz > 3000000) continue;
      unsigned char *a = malloc(n*sz+1), *b = malloc(n*sz+1), *guard = malloc(n*sz+1);
      for (int pat = 0; pat < 8; pat++) {
        fill(a, n, sz, pat);
        memcpy(b, a, n*sz);
        qsort(a, n, sz, cmp);
        glibc_sort(b, n, sz, cmp);
        if (n*sz && memcmp(a, b, n*sz) != 0) { printf("MISMATCH size %zu n %zu %s\n", sz, n, pname[pat]); return 1; }
        checked++;
      }
      free(a); free(b); free(guard);
    }
  }
  size_t big[][2] = {{100000,1},{100000,3},{100000,4},{100000,12},{100000,8}};
  for (size_t k = 0; k < 5; k++) {
    size_t n = big[k][0], sz = big[k][1]; g_size = sz;
    unsigned char *a = malloc(n*sz), *b = malloc(n*sz);
    for (int pat = 0; pat < 8; pat++) {
      fill(a, n, sz, pat); memcpy(b, a, n*sz);
      qsort(a, n, sz, cmp); glibc_sort(b, n, sz, cmp);
      if (memcmp(a, b, n*sz) != 0) { printf("MISMATCH size %zu n %zu %s\n", sz, n, pname[pat]); return 1; }
      checked++;
    }
    free(a); free(b);
  }
  printf("ok %ld\n", checked);
  return 0;
}
