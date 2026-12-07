#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

struct rec { long long id; double score; char tag[6]; };
int main_compare(const void *a, const void *b);
long long main_scale(long long a, double b);

struct rec lib_make(long long id, double score, const char *tag) {
	struct rec r = { id, score, "" };
	strncpy(r.tag, tag, sizeof r.tag - 1);
	return r;
}

double lib_total(struct rec a, struct rec b, int n, ...) {
	va_list ap;
	va_start(ap, n);
	double total = a.id + a.score + b.id + b.score;
	for (int i = 0; i < n; i++) total += va_arg(ap, double);
	va_end(ap);
	return total;
}

int lib_sort_sum(int *values, int n) {
	qsort(values, n, sizeof *values, main_compare);
	int sum = 0;
	for (int i = 0; i < n; i++) sum += values[i];
	return sum;
}

long long lib_apply(long long (*f)(long long, double), long long a, double b) { return f(a, b) + f(1, 1.0); }

int lib_format(char *out, int n, struct rec r) {
	return snprintf(out, n, "%lld:%.3f:%s:%5.1e", r.id, r.score, r.tag, r.score * 1e6);
}
