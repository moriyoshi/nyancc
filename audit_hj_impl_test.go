package nyancc

import "testing"

// These tests pin the implementation-defined choices recorded in
// docs/IMPLEMENTATION_DEFINED.md that are the same on every target.

// J.3.6 (3), (4): out-of-range signed conversion wraps modulo 2^N, right
// shift of a negative value is arithmetic, and shifts by the width or more
// give zero (or the sign fill for a negative right shift) rather than
// being masked.
func TestAuditHJIntegerChoices(t *testing.T) {
	auditRun(t, `
int f(void) {
	volatile long long big = 0x1234567890ABCDEFLL;
	volatile unsigned u = 4000000000u;
	volatile int n = -8, w = 32, w2 = 64;
	volatile long long l = 1;
	int r = 0;
	if ((int)big != -1867788817) r |= 1;
	if ((short)big != -12817) r |= 2;
	if ((signed char)big != -17) r |= 4;
	if ((int)u != -294967296) r |= 8;
	if ((n >> 1) != -4 || (n >> 31) != -1) r |= 16;
	if ((n >> w) != -1 || (1 << w) != 0 || (l << w2) != 0) r |= 32;
	if ((-7 / 2) != -3 || (-7 % 2) != -1) r |= 64;
	return r;
}
`, 0)
}

// J.3.5 (9), (10): multi-character constants take the first character as the
// most significant byte; wide ones take the last character.
func TestAuditHJCharacterConstants(t *testing.T) {
	auditRun(t, `
int f(void) {
	int r = 0;
	if ('ab' != 24930) r |= 1;
	if ('abcd' != 1633837924) r |= 2;
	if (L'ab' != 98) r |= 4;
	if (sizeof(u8"é") != 3 || (unsigned char)"é"[0] != 0xc3) r |= 8;
	if (u"\U0001F600"[0] != 0xd83d || u"\U0001F600"[1] != 0xde00) r |= 16;
	if (L'\U0001F600' != 0x1F600) r |= 32;
	return r;
}
`, 0)
}

// J.3.10 (1), (4), (5): plain int bit-fields are signed, bit-fields are
// allocated from the low bit and may not straddle a unit of the declared type.
func TestAuditHJBitfieldLayout(t *testing.T) {
	skipOnILP32Host(t)
	auditRun(t, `
struct A { char a; int b:3; int c:7; char d; };
struct B { int a:4; long long b:40; int c:30; };
struct C { unsigned a:1; unsigned :0; unsigned b:1; };
struct D { char a; short b:9; char c; };
struct E { int a:20; int b:20; int c:20; };
int f(void) {
	int r = 0;
	struct A x = {0};
	x.b = 5;
	if (x.b != -3) r |= 1;
	if (sizeof(struct A) != 4 || sizeof(struct B) != 16 || sizeof(struct C) != 8) r |= 2;
	if (sizeof(struct D) != 6 || sizeof(struct E) != 12) r |= 4;
	unsigned char *p = (unsigned char *)&x;
	if (p[1] != 5) r |= 8;
	return r;
}
`, 0)
}

// J.3.10 (7): an enumeration whose constants all fit in int has type int; one
// whose constants do not fit in int takes the first of unsigned int, long,
// unsigned long that holds them.
func TestAuditHJEnumCompatibleType(t *testing.T) {
	skipOnILP32Host(t)
	auditRun(t, `
enum A { A0 = -1, A1 = 5 };
enum B { B0 = 0x80000000 };
enum C { C0 = -1, C1 = 0xffffffffL };
enum D { D0 = 0xffffffffffffffffULL };
int f(void) {
	int r = 0;
	if (_Generic((enum A)0, int: 0, default: 1)) r |= 1;
	if (_Generic((enum B)0, unsigned: 0, default: 1)) r |= 2;
	if (_Generic((enum C)0, long: 0, default: 1)) r |= 4;
	if (_Generic((enum D)0, unsigned long: 0, default: 1)) r |= 8;
	return r;
}
`, 0)
}

// J.3.13 and 5.2.5.3.3: FLT_ROUNDS reflects the dynamic rounding mode.
func TestAuditHJFltRoundsTracksMode(t *testing.T) {
	skipOnILP32Host(t)
	audit7Run(t, false, `
#include <fenv.h>
#include <float.h>
int f(void) {
	int r = 0;
	if (FLT_ROUNDS != 1) r |= 1;
	fesetround(FE_UPWARD);   if (FLT_ROUNDS != 2) r |= 2;
	fesetround(FE_DOWNWARD); if (FLT_ROUNDS != 3) r |= 4;
	fesetround(FE_TOWARDZERO); if (FLT_ROUNDS != 0) r |= 8;
	fesetround(FE_TONEAREST);
	return r;
}
`, 0)
}

// 6.4.4.5 and 6.10.2: a character constant in #if has the value it has in the
// execution character set.
func TestAuditHJPPCharacterConstant(t *testing.T) {
	auditRun(t, `
#if 'a' != 97 || '\n' != 10 || 'ab' != 24930
#error wrong
#endif
int f(void) { return 1; }
`, 1)
}
