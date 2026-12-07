/* Hosted 386 differential: variadic calls into glibc and variadic definitions
   that forward their va_list to glibc, long long and double on the stack. */
#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <errno.h>
#include <wchar.h>
#include <locale.h>
#include <stdint.h>

static int format(char *out, size_t n, const char *fmt, ...) {
	va_list ap;
	va_start(ap, fmt);
	int r = vsnprintf(out, n, fmt, ap);
	va_end(ap);
	return r;
}

static double sum(int n, ...) {
	va_list ap, copy;
	va_start(ap, n);
	va_copy(copy, ap);
	double total = 0;
	for (int i = 0; i < n; i++) total += va_arg(ap, double);
	va_end(ap);
	long long count = 0;
	for (int i = 0; i < n; i++) count += (long long)va_arg(copy, double);
	va_end(copy);
	return total + count;
}

static void logf_(const char *tag, const char *fmt, ...) {
	va_list ap;
	va_start(ap, fmt);
	printf("[%s] ", tag);
	vprintf(fmt, ap);
	va_end(ap);
}

struct big { long long a; double b; char c[10]; };

int main(void) {
	char buf[200];
	int r = format(buf, sizeof buf, "%d %lld %f %s %c %llx %zu", -1, 1LL << 40, 1.5, "s", 'c', 0xabcdef0123456789ULL, (size_t)99);
	printf("%d [%s]\n", r, buf);
	printf("sum %g\n", sum(4, 1.5, 2.5, 3.5, 4.5));
	logf_("t", "%d %s %.3f %lld %u\n", 5, "five", 5.5, -5LL, 5u);
	r = snprintf(buf, sizeof buf, "%s|%10.4s|%-6d|%06.2f|%x", "abc", "abcdefgh", 42, 3.14159, 48879);
	printf("%d [%s]\n", r, buf);
	setlocale(LC_ALL, "C");
	wchar_t w[32];
	swprintf(w, 32, L"%d %ls %lc", 5, L"wide", (wint_t)'x');
	printf("wide %ls %zu\n", w, wcslen(w));
	wprintf(L"wprintf %d\n", 3);
	printf("mbstowcs %zu\n", mbstowcs(w, "hello", 32));
	errno = 0;
	FILE *f = fopen("/nonexistent/dir/file", "r");
	printf("errno %d %d %s\n", f == NULL, errno == ENOENT, strerror(errno));
	errno = 0;
	printf("sqrt-domain %d\n", errno);
	fflush(stdout);
	perror("perror-to-stderr");
	fprintf(stderr, "stderr\n");
	printf("no newline at exit");
	return 3;
}
