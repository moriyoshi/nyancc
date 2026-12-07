#include <stdio.h>
#include <stdarg.h>
#include <stdint.h>
struct S { int a, b, c, d; double e; };
static struct S mk(int n) { int v[n]; for (int i = 0; i < n; i++) v[i] = i; struct S s = { v[0], v[n-1], n, (int)sizeof v, n * 1.5 }; return s; }
static struct S pass(struct S s, int n) { char *p = __builtin_alloca(n); p[0] = (char)s.a; p[n-1] = (char)s.b; s.c += p[0] + p[n-1]; return s; }
static int va(int n, ...) { va_list ap; va_start(ap, n); int a[n]; for (int i = 0; i < n; i++) a[i] = va_arg(ap, int); va_end(ap); int s = 0; for (int i = 0; i < n; i++) s += a[i]; return s; }
static long long big(int n) { char big[12000]; int a[n]; big[0] = 1; big[11999] = 2; for (int i = 0; i < n; i++) a[i] = i; return big[0] + big[11999] + a[n-1] + (long long)sizeof a; }
static double dbl(int n, double x) { double a[n]; for (int i = 0; i < n; i++) a[i] = x * i; return a[n-1] + sizeof a; }
static int sw(int k, int n) { switch (k) { case 1: { int a[n]; a[0] = 1; return a[0]; } case 2: { char *p = __builtin_alloca(n); p[0] = 2; return p[0]; } default: return 0; } }
static int vlaparam(int n, int m, int (*p)[m]) { int s = 0; for (int i = 0; i < n; i++) for (int j = 0; j < m; j++) s += p[i][j]; return s; }
static int callvp(int n, int m) { int a[n][m]; for (int i = 0; i < n; i++) for (int j = 0; j < m; j++) a[i][j] = i * m + j; return vlaparam(n, m, a); }
static int sz(int n) { int a[n][n+1]; return (int)(sizeof a / sizeof a[0]) + (int)sizeof a[0][0] + (int)(sizeof(a[1]) ); }
static int ptrdiff(int n) { int a[n]; return (int)(&a[n-1] - &a[0]) + (int)((char*)&a[n-1] - (char*)a); }
static int sdiff(int n) { char a[n]; char b[n]; return (int)(&a[0] == &b[0]) + (int)((uintptr_t)a != (uintptr_t)b); }
int main(void) {
  struct S s = mk(10); printf("%d %d %d %d %g\n", s.a, s.b, s.c, s.d, s.e);
  s = pass(s, 600); printf("%d %d %d %d %g\n", s.a, s.b, s.c, s.d, s.e);
  printf("%d %d\n", va(3, 1, 2, 3), va(4, 10, 20, 30, 40));
  printf("%lld %lld\n", big(10), big(1000));
  printf("%g %g\n", dbl(5, 2.5), dbl(100, 0.5));
  printf("%d %d %d\n", sw(1, 5), sw(2, 700), sw(3, 1));
  printf("%d %d\n", callvp(3, 4), callvp(30, 40));
  printf("%d %d\n", sz(5), sz(20));
  printf("%d %d\n", ptrdiff(5), ptrdiff(500));
  printf("%d\n", sdiff(3));
  return 0;
}
