/* Cross-ABI hosted test: this unit and cross_lib.c are built by nyancc or by
   gcc -m32 in every combination, with glibc. main calls the library's
   functions (structures by value, long long, double, callbacks, variadics)
   and the library calls back into functions defined here. */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

struct rec { long long id; double score; char tag[6]; };

struct rec lib_make(long long id, double score, const char *tag);
double lib_total(struct rec a, struct rec b, int n, ...);
int lib_sort_sum(int *values, int n);
long long lib_apply(long long (*f)(long long, double), long long a, double b);
int lib_format(char *out, int n, struct rec r);

long long main_scale(long long a, double b) { return (long long)(a * b); }

int main_compare(const void *a, const void *b) {
	int x = *(const int *)a, y = *(const int *)b;
	return x < y ? 1 : x > y ? -1 : 0; /* descending */
}

int main(void) {
	struct rec a = lib_make(5000000000LL, 2.5, "alpha");
	struct rec b = lib_make(-7, -0.125, "beta");
	printf("make %lld %g %s | %lld %g %s\n", a.id, a.score, a.tag, b.id, b.score, b.tag);
	printf("total %g\n", lib_total(a, b, 3, 1.5, 2.5, 3.5));
	int values[] = { 5, 3, 9, 1, 7, 2 };
	int sum = lib_sort_sum(values, 6);
	printf("sort %d first %d last %d\n", sum, values[0], values[5]);
	printf("apply %lld\n", lib_apply(main_scale, 1000000, 2.5));
	char out[80];
	int n = lib_format(out, sizeof out, a);
	printf("format %d [%s]\n", n, out);
	return 0;
}
