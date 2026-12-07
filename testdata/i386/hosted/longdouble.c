/* Hosted 386 differential: long double (x87 80-bit, 12 bytes, alignment 4):
   arithmetic, comparisons, conversions, special values, aggregates, passing
   by value, returning in st(0), variadics, <float.h> and the glibc functions.
   Exact comparison through %La. */
#include <float.h>
#include <math.h>
#include <stdarg.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

typedef long double ld;

struct S { char c; ld x; int i; };
struct P { ld a[2]; short s; };
union U { ld x; unsigned char b[12]; };

static void show(const char *what, ld x) { printf("%-12s %La %.20Lg\n", what, x, x); }
static void showi(const char *what, long long v) { printf("%-12s %lld\n", what, v); }
static void showu(const char *what, unsigned long long v) { printf("%-12s %llu\n", what, v); }

static ld add3(ld a, ld b, ld c) { return a + b + c; }
static ld mixed(int i, ld a, double d, ld b, char c) { return i * a + d * b + c; }
static struct S make(ld x, int i) { struct S s; memset(&s, 0, sizeof s); s.c = 'q'; s.x = x * 2; s.i = i; return s; }
static ld by_struct(struct S s, struct P p) { return s.x + p.a[0] + p.a[1] + s.i + p.s; }
static ld by_pointer(const ld *p, int n) { ld t = 0; for (int i = 0; i < n; i++) t += p[i]; return t; }
static ld neg(ld x) { return -x; }
static ld ident(ld x) { return x; }
static float to_f(ld x) { return (float)x; }
static double to_d(ld x) { return (double)x; }

static ld vsum(int n, ...) {
	va_list ap, ap2;
	va_start(ap, n);
	va_copy(ap2, ap);
	ld t = 0;
	for (int i = 0; i < n; i++) t += va_arg(ap, ld);
	va_end(ap);
	for (int i = 0; i < n; i++) t += (ld)va_arg(ap2, ld) * 0.5L;
	va_end(ap2);
	return t;
}

static volatile ld v1 = 1.0L, v3 = 3.0L, vtenth = 0.1L, vhuge = 1e4000L, vzero = 0.0L;
static volatile double vd = 0.1;
static volatile float vf = 0.1f;
static volatile int vi = -7;
static volatile unsigned vu = 4000000000u;
static volatile long long vll = -9007199254740993LL;
static volatile unsigned long long vull = 18446744073709551615ULL;

int main(void) {
	printf("sizeof %d align %d S %d@%d P %d@%d U %d\n", (int)sizeof(ld), (int)_Alignof(ld),
		(int)sizeof(struct S), (int)offsetof(struct S, x), (int)sizeof(struct P), (int)offsetof(struct P, a), (int)sizeof(union U));
	printf("float.h %d %d %d %d %d %d %d\n", LDBL_MANT_DIG, LDBL_DIG, LDBL_DECIMAL_DIG, LDBL_MIN_EXP, LDBL_MAX_EXP, LDBL_MIN_10_EXP, LDBL_MAX_10_EXP);
	show("LDBL_MAX", LDBL_MAX);
	show("LDBL_MIN", LDBL_MIN);
	show("LDBL_EPSILON", LDBL_EPSILON);
	show("LDBL_TRUE_MIN", LDBL_TRUE_MIN);
	printf("FLT_EVAL_METHOD %d DECIMAL_DIG %d\n", FLT_EVAL_METHOD, DECIMAL_DIG);

	/* literals */
	show("1.5L", 1.5L);
	show("0.1L", 0.1L);
	show("1e-4000L", 1e-4000L);
	show("1e4000L", 1e4000L);
	show("hex", 0x1.8p-3L);
	show("hex2", 0xA.BCDEFp+100L);
	show("pi", 3.14159265358979323846264338327950288L);
	show("subnorm", 3.645199531882474602528405933619419e-4951L);
	show("-0.0L", -0.0L);

	/* arithmetic, run time */
	ld a = vtenth, b = v3, c = v1;
	show("a+b", a + b);
	show("a-b", a - b);
	show("a*b", a * b);
	show("a/b", a / b);
	show("c/b", c / b);
	show("neg", -a);
	show("+a", +a);
	show("mix", a * b - c / b + 2);
	show("int mix", a + vi);
	show("dbl mix", a + vd);
	show("flt mix", a * vf);
	ld acc = 0;
	for (int i = 1; i <= 30; i++) acc += 1.0L / i;
	show("harmonic", acc);
	acc = 1;
	acc *= 7; acc /= 3; acc -= 1; acc += 0.25L;
	show("compound", acc);
	ld inc = 1.5L;
	inc++; ++inc; inc--;
	show("incdec", inc);

	/* special values */
	ld inf = vhuge * vhuge, nan = vzero / vzero, nz = -vzero;
	show("inf", inf);
	show("-inf", -inf);
	show("nan", nan != nan ? 1.0L : 0.0L);
	show("nz", nz);
	show("1/-0", 1 / nz);
	show("inf-inf", (inf - inf) != (inf - inf) ? 1.0L : 0.0L);
	show("inf*0", (inf * vzero) != (inf * vzero) ? 1.0L : 0.0L);
	show("max*2", LDBL_MAX * 2);
	show("min/2", LDBL_MIN / vd * vd);
	show("denorm", LDBL_TRUE_MIN * 3);
	printf("isnan %d %d isinf %d %d signbit %d %d\n", !!isnan(nan), !!isnan(a), !!isinf(inf), !!isinf(a), !!signbit(nz), !!signbit(a));

	/* comparisons, including unordered and signed zero */
	ld vals[] = {-inf, -2.5L, -0.0L, 0.0L, LDBL_TRUE_MIN, 1.0L, 1.0L + LDBL_EPSILON, 2.5L, LDBL_MAX, inf, nan};
	int n = sizeof vals / sizeof vals[0];
	for (int i = 0; i < n; i++) {
		for (int j = 0; j < n; j++) {
			ld x = vals[i], y = vals[j];
			printf("%d%d%d%d%d%d ", x < y, x <= y, x > y, x >= y, x == y, x != y);
		}
		printf("| %d %d\n", !vals[i], vals[i] ? 1 : 2);
	}
	printf("%d %d %d\n", a < 1, a > 0.05, 3 == b);
	printf("%d %d\n", a < vd, a > vf);

	/* conversions to long double */
	show("from int", (ld)vi);
	show("from uint", (ld)vu);
	show("from ll", (ld)vll);
	show("from ull", (ld)vull);
	show("from ull hi", (ld)(vull - 1));
	show("from uint max", (ld)4294967295u);
	show("from char", (ld)(signed char)-5);
	show("from short", (ld)(unsigned short)65535);
	show("from bool", (ld)(_Bool)vi);
	show("from float", (ld)vf);
	show("from double", (ld)vd);
	show("from 2^63", (ld)9223372036854775808ULL);
	/* conversions from long double */
	ld probes[] = {0.0L, 0.5L, 0.99999L, 1.0L, -1.5L, -0.9L, 123456789.75L, -123456789.75L, 2147483647.5L, -2147483648.5L,
		4294967295.75L, 9007199254740993.0L, 9223372036854775807.0L, -9223372036854775808.0L, 9223372036854775808.0L, 18446744073709549568.0L, 18446744073709551615.0L};
	for (size_t i = 0; i < sizeof probes / sizeof probes[0]; i++) {
		ld x = probes[i];
		printf("%La:", x);
		if (x > -2147483649.0L && x < 2147483648.0L) printf(" i%d", (int)x);
		if (x > -1.0L && x < 4294967296.0L) printf(" u%u", (unsigned)x);
		if (x > -9223372036854775809.0L && x < 9223372036854775808.0L) printf(" l%lld", (long long)x);
		if (x > -1.0L && x < 18446744073709551616.0L) printf(" U%llu", (unsigned long long)x);
		if (x > -129.0L && x < 128.0L) printf(" c%d", (signed char)x);
		if (x > -1.0L && x < 65536.0L) printf(" h%u", (unsigned short)x);
		printf(" b%d f%a d%a\n", (_Bool)x, (double)(float)x, (double)x);
	}
	printf("%a %a %a %a\n", (double)vtenth, (double)LDBL_MAX, (double)LDBL_MIN, (double)inf);
	printf("%a %a %a\n", (double)(float)vtenth, (double)(float)LDBL_MAX, (double)(float)(vtenth * 1e-4000L));
	showi("ll", (long long)(vtenth * 1e19L));
	showu("ull", (unsigned long long)(v1 * 1.8e19L));

	/* aggregates, pass and return */
	show("add3", add3(a, b, c));
	show("mixed", mixed(3, a, vd, b, 'a'));
	struct S s = make(a, 9);
	printf("S %c %d ", s.c, s.i);
	show("S.x", s.x);
	struct P p = {{1.25L, 2.5L}, 7};
	show("by_struct", by_struct(s, p));
	ld arr[4] = {a, b, c, 0.5L};
	show("by_pointer", by_pointer(arr, 4));
	show("neg()", neg(a));
	show("ident", ident(LDBL_MAX));
	printf("%a %a\n", to_f(a), to_d(a));
	show("vsum", vsum(4, a, b, c, 0.25L));
	show("vsum0", vsum(0));
	union U u;
	memset(&u, 0xaa, sizeof u);
	u.x = 1.0L;
	printf("bytes %02x%02x%02x%02x%02x%02x%02x%02x%02x%02x\n", u.b[0], u.b[1], u.b[2], u.b[3], u.b[4], u.b[5], u.b[6], u.b[7], u.b[8], u.b[9]);
	ld (*fp)(ld) = ident;
	show("fp", fp(0x1p-16000L));
	show("cond", vi < 0 ? a : b);
	show("comma", (vi, b));
	ld *pp = &arr[2];
	*pp += 1;
	show("deref", *pp * 2);

	/* glibc */
	char buf[128];
	snprintf(buf, sizeof buf, "%Lf|%Le|%Lg|%.3Lf|%10.2Lf|%La", a, b, 1e100L, 2.0L / 3, 12345.6789L, 0.1L);
	puts(buf);
	ld parsed = strtold("3.14159265358979323846264338327950288", NULL);
	show("strtold", parsed);
	ld l2 = 0; int ok = sscanf("2.718281828459045235360287", "%Lf", &l2);
	printf("sscanf %d\n", ok);
	show("scanf", l2);
	show("sqrtl", sqrtl(2.0L));
	show("fabsl", fabsl(-a));
	show("powl", powl(2.0L, 0.5L));
	show("floorl", floorl(-a * 10));
	show("ldexpl", ldexpl(a, 100));
	int e; ld fr = frexpl(1234.5L, &e);
	show("frexpl", fr);
	printf("exp %d\n", e);
	show("fmal", fmal(a, b, c));
	show("copysignl", copysignl(3.0L, -0.0L));
	printf("llrintl %lld lrintl %ld\n", llrintl(2.5L), lrintl(-3.5L));
	return 0;
}
