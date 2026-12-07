/* Long double cross-ABI test: built with ldcross_lib.c by nyancc or gcc -m32 in
   every combination: long double arguments (three stack words), st(0) results,
   structures holding one, variadics and a callback in both directions. */
#include <stdio.h>

struct pair { char tag; long double v; int n; };

long double ll_mul(long double a, long double b);
long double ll_mix(int i, long double a, double d, long double b, char c);
struct pair ll_pair(long double v, int n);
long double ll_pair_sum(struct pair a, struct pair b);
long double ll_vsum(int n, ...);
long double ll_call(long double (*f)(long double, int), long double x, int n);
int ll_format(char *out, long double v);
int ll_cmp(long double a, long double b);

long double main_scale(long double x, int n) { return x * n + 0.25L; }

int main(void) {
	long double a = 1.0L / 3, b = 0x1p-300L;
	printf("mul %La\n", ll_mul(a, b));
	printf("mix %La\n", ll_mix(3, a, 0.1, b, 'a'));
	struct pair p = ll_pair(a, 4), q = ll_pair(-b, 5);
	printf("pair %c %La %d | %c %La %d\n", p.tag, p.v, p.n, q.tag, q.v, q.n);
	printf("pair_sum %La\n", ll_pair_sum(p, q));
	printf("vsum %La %La\n", ll_vsum(3, a, b, 2.0L), ll_vsum(0));
	printf("call %La\n", ll_call(main_scale, a, 7));
	char buf[64];
	int len = ll_format(buf, a * 1e10L);
	printf("format %d %s\n", len, buf);
	printf("cmp %d %d %d\n", ll_cmp(a, b), ll_cmp(b, a), ll_cmp(a, a));
	return 0;
}
