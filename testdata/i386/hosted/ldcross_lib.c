/* Library half of the long double cross-ABI test (see ldcross_main.c). */
#include <stdarg.h>
#include <stdio.h>

struct pair { char tag; long double v; int n; };

long double ll_mul(long double a, long double b) { return a * b; }
long double ll_mix(int i, long double a, double d, long double b, char c) { return i * a + d * b + c; }
struct pair ll_pair(long double v, int n) { struct pair p = { 'p', v + 0.5L, n }; return p; }
long double ll_pair_sum(struct pair a, struct pair b) { return a.v + b.v + a.n + b.n + a.tag; }
long double ll_vsum(int n, ...) {
	va_list ap;
	va_start(ap, n);
	long double t = 0;
	for (int i = 0; i < n; i++) t += va_arg(ap, long double);
	va_end(ap);
	return t;
}
long double ll_call(long double (*f)(long double, int), long double x, int n) { return f(x, n) * 2; }
int ll_format(char *out, long double v) { return sprintf(out, "%.15Lg", v); }
int ll_cmp(long double a, long double b) { return a < b ? -1 : a > b ? 1 : 0; }
