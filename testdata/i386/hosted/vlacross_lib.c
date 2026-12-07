#include <alloca.h>
#include <stdio.h>
#include <string.h>

struct rec { long long id; double score; };
int main_callback(int n, long long id);
struct rec main_make(int n);

/* A VLA function that calls back into gcc code, which calls back again. */
int lib_vla_sum(int n) {
	int a[n];
	for (int i = 0; i < n; i++) a[i] = main_callback(i, i * 100000LL);
	int s = 0;
	for (int i = 0; i < n; i++) s += a[i];
	return s;
}

/* The VLA survives a call returning a structure by value through a hidden pointer. */
double lib_vla_record(int n) {
	double d[n];
	for (int i = 0; i < n; i++) { struct rec r = main_make(i); d[i] = r.score + (double)r.id; }
	double s = 0;
	for (int i = 0; i < n; i++) s += d[i];
	return s;
}

/* alloca, then a variadic call to glibc. */
int lib_alloca_format(char *out, int n, int count) {
	char *tmp = alloca(n + 1);
	memset(tmp, 'x', n);
	tmp[n] = 0;
	return snprintf(out, 64, "%s:%d:%lld:%.2f", tmp, count, 1234567890123LL, 2.5);
}

/* A big VLA and an alloca block together, 2-D. */
long long lib_two_dim(int r, int c) {
	long long m[r][c];
	char *p = alloca(r * c);
	for (int i = 0; i < r; i++) for (int j = 0; j < c; j++) { m[i][j] = (long long)i * 1000003 + j; p[i * c + j] = (char)(i + j); }
	long long s = 0;
	for (int i = 0; i < r; i++) for (int j = 0; j < c; j++) s += m[i][j] + p[i * c + j];
	return s + (long long)sizeof m;
}

/* Called from gcc code that then calls it again: the stack stays balanced. */
int lib_recurse(int n) {
	if (n == 0) return 0;
	char a[n * 40 + 300];
	a[0] = (char)n;
	return a[0] + main_callback(n, 1) + lib_recurse(n - 1);
}
