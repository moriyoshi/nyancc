/* Hosted 386 differential: stdlib, string, ctype, callbacks, atexit, argv. */
#define _POSIX_C_SOURCE 200809L
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <ctype.h>
#include <errno.h>
#include <limits.h>
#include <assert.h>
#include <stdint.h>

struct item { int key; char name[8]; double weight; };

static int cmp_int(const void *a, const void *b) {
	int x = *(const int *)a, y = *(const int *)b;
	return (x > y) - (x < y);
}

static int cmp_item(const void *a, const void *b) {
	const struct item *x = a, *y = b;
	if (x->weight != y->weight) return x->weight < y->weight ? -1 : 1;
	return strcmp(x->name, y->name);
}

static int comparisons;
static int cmp_counting(const void *a, const void *b) {
	comparisons++;
	return cmp_int(a, b);
}

static void exit_a(void) { puts("atexit a"); }
static void exit_b(void) { puts("atexit b"); }
static void exit_c(void) { fputs("atexit c (no newline, flushed at exit)", stdout); }

struct pair { long long a; double b; };
static struct pair make_pair(long long a, double b) { struct pair p = { a, b }; return p; }
static double apply(struct pair (*f)(long long, double), long long a, double b) {
	struct pair p = f(a, b);
	return p.a + p.b;
}

int main(int argc, char **argv) {
	atexit(exit_a);
	atexit(exit_b);
	atexit(exit_c);
	printf("argc %d\n", argc);
	for (int i = 1; i < argc; i++) printf("argv[%d]=%s\n", i, argv[i]);
	const char *env = getenv("NYANCC_HOSTED_TEST");
	printf("getenv %s %d\n", env ? env : "(null)", getenv("NYANCC_NO_SUCH_VARIABLE") == NULL);

	/* malloc, realloc, calloc */
	int *v = malloc(10 * sizeof *v);
	for (int i = 0; i < 10; i++) v[i] = (i * 7919) % 31;
	v = realloc(v, 1000 * sizeof *v);
	for (int i = 10; i < 1000; i++) v[i] = (i * 104729) % 1009;
	long sum = 0;
	for (int i = 0; i < 1000; i++) sum += v[i];
	printf("sum %ld\n", sum);
	qsort(v, 1000, sizeof *v, cmp_int);
	int sorted = 1;
	for (int i = 1; i < 1000; i++) if (v[i - 1] > v[i]) sorted = 0;
	printf("sorted %d first %d last %d\n", sorted, v[0], v[999]);
	int key = v[500];
	int *found = bsearch(&key, v, 1000, sizeof *v, cmp_int);
	printf("bsearch %d\n", found != NULL && *found == key);
	comparisons = 0;
	qsort(v, 1000, sizeof *v, cmp_counting);
	printf("comparisons>0 %d\n", comparisons > 0);
	free(v);
	char *z = calloc(33, 1);
	int allzero = 1;
	for (int i = 0; i < 33; i++) if (z[i]) allzero = 0;
	printf("calloc %d\n", allzero);
	free(z);
	void *big = malloc((size_t)-1);
	printf("malloc-huge %d\n", big == NULL);

	struct item items[] = { {3, "c", 2.5}, {1, "a", 1.5}, {2, "b", 1.5}, {4, "d", -1} };
	qsort(items, 4, sizeof items[0], cmp_item);
	for (int i = 0; i < 4; i++) printf("item %d %s %g\n", items[i].key, items[i].name, items[i].weight);

	/* string conversions */
	char *end;
	printf("strtol %ld %ld %ld\n", strtol("  -123abc", &end, 10), strtol("0x1f", NULL, 16), strtol("777", NULL, 8));
	printf("end [%s]\n", strtol("12xyz", &end, 10) ? end : "");
	errno = 0;
	long big_l = strtol("99999999999999999999", NULL, 10);
	printf("strtol-range %ld %d\n", big_l, errno == ERANGE);
	errno = 0;
	unsigned long ul = strtoul("4294967296", NULL, 10);
	printf("strtoul-range %lu %d\n", ul, errno == ERANGE);
	printf("strtoll %lld %lld\n", strtoll("-9223372036854775808", NULL, 10), strtoll("9223372036854775807", NULL, 10));
	printf("strtoull %llu\n", strtoull("18446744073709551615", NULL, 10));
	printf("binary %ld %lu %lld\n", strtol("0b1011", NULL, 0), strtoul("0B111", NULL, 2), strtoll("-0b101", NULL, 2));
	errno = 0;
	long over = strtol("0b11111111111111111111111111111111", NULL, 0);
	printf("binary-range %ld %d\n", over, errno == ERANGE);
	errno = 0;
	long under = strtol("-0b100000000000000000000000000000000", NULL, 0);
	printf("binary-range-neg %ld %d\n", under, errno == ERANGE);
	printf("strtod %g %g %g %.17g\n", strtod("3.5e2xyz", &end), strtod("-0.0625", NULL), strtod("inf", NULL), strtod("0.1", NULL));
	printf("strtof %.9g\n", (double)strtof("1.1", NULL));
	printf("atoi %d atol %ld atof %g\n", atoi("  42  "), atol("-7"), atof("2.25"));
	printf("abs %d %ld %lld\n", abs(-5), labs(-6L), llabs(-7LL));
	div_t d = div(-7, 2); ldiv_t ld = ldiv(-7, 2); lldiv_t lld = lldiv(-7000000000LL, 3);
	printf("div %d %d %ld %ld %lld %lld\n", d.quot, d.rem, ld.quot, ld.rem, lld.quot, lld.rem);
	srand(1);
	int r1 = rand(), r2 = rand();
	printf("rand %d %d %d\n", r1, r2, RAND_MAX);

	/* string.h */
	char buf[64] = "hello";
	strcat(buf, ", world");
	printf("%s %zu %d %d\n", buf, strlen(buf), strcmp("a", "b") < 0, strncmp("abc", "abd", 2));
	printf("chr %s rchr %s str %s\n", strchr(buf, 'o'), strrchr(buf, 'o'), strstr(buf, "wor"));
	printf("spn %zu cspn %zu pbrk %s\n", strspn("aabbc", "ab"), strcspn("abcd", "cd"), strpbrk("xyz", "zy"));
	char tok[] = "a,b;;c";
	for (char *t = strtok(tok, ",;"); t; t = strtok(NULL, ",;")) printf("tok %s\n", t);
	memset(buf, 'x', 5); buf[5] = 0;
	printf("memset %s memcmp %d\n", buf, memcmp("abc", "abd", 3) < 0);
	memmove(buf + 1, buf, 4); printf("memmove %s\n", buf);
	char *dup = strdup("duplicate");
	printf("strdup %s %zu\n", dup, strlen(dup));
	free(dup);
	printf("strerror %s\n", strerror(ENOENT));
	printf("strnlen %zu\n", strnlen("abcdef", 3));
	/* ctype */
	int alpha = 0, digit = 0, space = 0, upper = 0, punct = 0;
	for (int c = 0; c < 256; c++) { alpha += isalpha(c) != 0; digit += isdigit(c) != 0; space += isspace(c) != 0; upper += isupper(c) != 0; punct += ispunct(c) != 0; }
	printf("ctype %d %d %d %d %d %c %c\n", alpha, digit, space, upper, punct, toupper('q'), tolower('Q'));
	/* struct by value through a function pointer */
	printf("struct %g\n", apply(make_pair, 5000000000LL, 0.5));
	assert(argc > 0);
	printf("done\n");
	if (argc > 3) exit(42);
	return 7;
}
