package nyancc

import "testing"

// F.8.5: static and constexpr initializers evaluate division at translation
// time with IEC 60559 results (infinity, NaN) instead of being diagnosed.
func TestAudit6xFloatingDivisionByZeroConstant(t *testing.T) {
	auditRun(t, `
constexpr double v = 0.0/0.0;
static float x = 0.0/0.0;
static double inf = 1.0/0;
static double ninf = -1.0/0.0;
static double ninf2 = 1.0/-0.0;
constexpr float finf = 5.0f/0.0f;
static long double lin = 1.0L/0;
static long double lnan = 0.0L/0.0L;
int f(void) {
	int r = 0;
	if (v != v) r |= 1;
	if (x != x) r |= 2;
	if (inf > 1e308 && inf == inf + 1) r |= 4;
	if (ninf < -1e308 && ninf2 == ninf) r |= 8;
	if (finf > 1e38f) r |= 16;
	if (lin > 1e300L && lin == lin + 1) r |= 32;
	if (lnan != lnan) r |= 64;
	return r;
}
`, 127)
}

// 6.10.5.2p3: a stray backslash outside a literal is not doubled.
func TestAudit6xStringizeStrayBackslash(t *testing.T) {
	a6xPP(t, "#define S(x) #x\nS(\\n) S(a \\ b) S(\"\\n\") S('\\\\')\n", `"\n" "a \ b" "\"\\n\"" "'\\\\'"`)
}

// 6.7.1: a constexpr declaration with a type specifier may declare several
// objects.
func TestAudit6xConstexprMultipleDeclarators(t *testing.T) {
	auditRun(t, `
constexpr int g = 1, h = g + 1, *np = nullptr;
constexpr double d = 0.5, *dp = 0;
int f(void) {
	constexpr int x = 3, y = x * 2;
	static constexpr int s = 4, t = s + 1;
	enum { E = x + y + g + h };
	int arr[x], *q = &arr[0];
	return E + t + (np == 0) + (dp == 0) + (int)(d * 2) + (int)(sizeof arr / sizeof *q);
}
`, 3+6+1+2+5+1+1+1+3)
}

// 6.6p12: -> and [] may be used to form an address constant from an integer
// constant converted to a pointer; no object is accessed.
func TestAudit6xAddressConstantFromIntegerBase(t *testing.T) {
	skipOnILP32Host(t)
	auditRun(t, `
struct S { char c; int a[4]; double d; };
static int *p = &((struct S *)0)->a[2];
static double *q = &((struct S *)16)->d;
static char *r = (char *)&((struct S *)0)->a[1];
int f(void) {
	return (int)(long)p + (int)(long)q + (int)(long)r;
}
`, 12+40+8)
}

// 6.10.11 EXAMPLE: LISTING(..\listing.dir) must produce the string literal
// "..\listing.dir" inside the _Pragma operand, which requires that a stray
// backslash is not doubled by the # operator.
func TestAudit6xPragmaOperatorListingExample(t *testing.T) {
	a6xPP(t, `#define LISTING(x) PRAGMA(listing on #x)
#define PRAGMA(x) _Pragma(#x)
#define S(x) #x
#define XS(x) S(x)
LISTING (..\listing.dir)
S(..\listing.dir)
after
`, `"..\listing.dir" after`)
}
