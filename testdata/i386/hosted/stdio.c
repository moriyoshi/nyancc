/* Hosted 386 differential: formatted output and input, files. */
#define _POSIX_C_SOURCE 200809L
#include <stdio.h>
#include <string.h>
#include <stdlib.h>
#include <stddef.h>
#include <stdint.h>
#include <inttypes.h>
#include <limits.h>

static volatile int vi = 42;
static volatile long long vll = -1234567890123456789LL;
static volatile unsigned long long vull = 18446744073709551615ULL;
static volatile double vd = 3.14159265358979323846;
static volatile float vf = 2.5f;

int main(void) {
	printf("int %d %i %u %x %X %o %#x %#o %5d|%-5d|%05d|%+d\n", vi, -vi, vi, 255, 255, 8, 255, 8, vi, vi, vi, vi);
	printf("long %ld %lu %lx\n", (long)LONG_MIN, (unsigned long)ULONG_MAX, (unsigned long)0xdeadbeefUL);
	printf("llong %lld %llu %llx %llo\n", vll, vull, vull, 0777ULL);
	printf("width %*d %-*d| %.*d\n", 6, vi, 6, vi, 5, vi);
	printf("char %c %c %5c|%-3c|\n", 'a', 65, 'z', 'q');
	printf("str %s %10s|%-10s|%.3s|\n", "hello", "hi", "hi", "abcdef");
	printf("double %f %e %g %G %.0f %.3f %10.2f|%-10.2f|\n", vd, vd, vd, vd * 1e-10, vd, vd, vd, vd);
	printf("double17 %.17g %.17g %.17g\n", vd, 0.1, 1.0 / 3.0);
	printf("float %f %g\n", (double)vf, (double)vf * 1e20);
	printf("special %f %f %f %g\n", 1.0 / (vd - vd), -1.0 / (vd - vd), (vd - vd) / (vd - vd), 1e300 * 1e300);
	printf("limits %d %d %u %" PRId64 " %" PRIu64 " %" PRIx32 " %" PRIdMAX "\n", INT_MIN, INT_MAX, UINT_MAX, INT64_MIN, UINT64_MAX, (uint32_t)0xcafe, (intmax_t)-5);
	printf("size %zu %zd %td %ju\n", sizeof(long double), (ssize_t)-3, (ptrdiff_t)-4, (uintmax_t)7);
	printf("percent 100%% done\n");
	char buf[64];
	int n = snprintf(buf, sizeof buf, "%d-%s-%.2f", 7, "x", 1.5);
	printf("snprintf %d [%s]\n", n, buf);
	n = snprintf(buf, 5, "%s", "truncated");
	printf("snprintf %d [%s]\n", n, buf);
	n = sprintf(buf, "%08.3f|%+.2e", -3.14159, 12345.678);
	printf("sprintf %d [%s]\n", n, buf);
	puts("puts line");
	fputs("fputs line\n", stdout);
	putchar('p'); putchar('\n');
	fprintf(stdout, "fprintf %d\n", 99);
	fprintf(stderr, "to stderr\n");

	int a = 0, b = 0; long long c = 0; double d = 0; char word[32] = "", ch = 0; unsigned x = 0;
	int got = sscanf("12 -34 5678901234567 2.5e3 token Z ff", "%d %d %lld %lf %31s %c %x", &a, &b, &c, &d, word, &ch, &x);
	printf("sscanf %d: %d %d %lld %g %s %c %x\n", got, a, b, c, d, word, ch, x);
	got = sscanf("abc", "%d", &a);
	printf("sscanf-fail %d\n", got);
	got = sscanf("10,20", "%d,%d", &a, &b);
	printf("sscanf-comma %d %d %d\n", got, a, b);

	/* file I/O */
	char name[64];
	snprintf(name, sizeof name, "/tmp/nyancc386_stdio_%d.txt", 1);
	FILE *f = fopen(name, "w");
	if (!f) { puts("fopen failed"); return 1; }
	for (int i = 0; i < 5; i++) fprintf(f, "line %d value %.2f\n", i, i * 1.25);
	fputc('X', f);
	fclose(f);
	f = fopen(name, "r");
	char line[80];
	while (fgets(line, sizeof line, f)) printf("read: %s", line);
	printf("\n");
	fseek(f, 5, SEEK_SET);
	{ int g = getc(f); printf("ftell %ld getc %c\n", ftell(f), g); }
	rewind(f);
	char all[200];
	size_t r = fread(all, 1, sizeof all, f);
	printf("fread %zu eof %d err %d\n", r, feof(f) != 0, ferror(f) != 0);
	fclose(f);
	f = fopen(name, "ab");
	fwrite("tail", 1, 4, f);
	fclose(f);
	f = fopen(name, "rb");
	fseek(f, -4, SEEK_END);
	fread(all, 1, 4, f);
	all[4] = 0;
	printf("tail [%s]\n", all);
	fclose(f);
	printf("remove %d\n", remove(name));
	printf("fopen-missing %d\n", fopen("/nonexistent/x", "r") == NULL);
	return 0;
}
