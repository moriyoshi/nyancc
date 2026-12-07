/* Hosted 386 differential: long double operations on pseudo-random operands
   (random sign, exponent and significand, so subnormals, huge values, NaN and
   infinity occur), reduced to one checksum per operation. */
#include <stdint.h>
#include <stdio.h>
#include <string.h>

typedef long double ld;

static uint64_t state = 88172645463325252ULL;
static uint64_t next(void) {
	state ^= state << 13;
	state ^= state >> 7;
	state ^= state << 17;
	return state;
}

static uint64_t hash(uint64_t h, ld x) {
	unsigned char b[12];
	memset(b, 0, sizeof b);
	memcpy(b, &x, 10);
	/* NaN payloads and unnormals are not canonical: fold every NaN to one value. */
	if (x != x) { memset(b, 0, sizeof b); b[7] = 0xc0; b[8] = 0xff; b[9] = 0x7f; }
	for (int i = 0; i < 10; i++) h = (h ^ b[i]) * 1099511628211ULL;
	return h;
}

static ld make(int kind) {
	uint64_t m = next();
	unsigned e = (unsigned)next();
	unsigned char b[12] = {0};
	switch (kind & 7) {
	case 0: e = 0x3fff - 70 + e % 140; break;      /* near one */
	case 1: e = e % 0x8000; break;                 /* anything */
	case 2: e = 1 + e % 64; break;                 /* tiny */
	case 3: e = 0x7ffe - e % 64; break;            /* huge */
	case 4: e = 0x3fff + 30 + e % 40; m &= ~0ULL << 20; break; /* integral-ish */
	case 5: e = 0; break;                          /* subnormal */
	default: e = 0x3fff - 5 + e % 70;
	}
	if (e) m |= 1ULL << 63; else m &= ~(1ULL << 63); /* normalized unless subnormal (no pseudo-denormals) */
	if (kind == 15) { e = 0x7fff; m = 1ULL << 63; } /* infinity */
	memcpy(b, &m, 8);
	e |= (next() & 1) << 15;
	memcpy(b + 8, &e, 2);
	ld x;
	memcpy(&x, b, 10);
	return x;
}

int main(void) {
	uint64_t add = 14695981039346656037ULL, sub = add, mul = add, div = add, neg = add, cmp = add, tod = add, tof = add, toi = add, tou = add, tol = add, toU = add, fromi = add, fromu = add, fromd = add;
	int count = 0;
	for (int i = 0; i < 6000; i++) {
		ld x = make(i), y = make(i / 3 + 1);
		if (x != x || y != y) continue;
		count++;
		add = hash(add, x + y);
		sub = hash(sub, x - y);
		mul = hash(mul, x * y);
		if (y != 0) div = hash(div, x / y);
		neg = hash(neg, -x);
		cmp = (cmp ^ ((x < y) | (x <= y) << 1 | (x > y) << 2 | (x >= y) << 3 | (x == y) << 4 | (x != y) << 5)) * 1099511628211ULL;
		tod = hash(tod, (ld)(double)x);
		tof = hash(tof, (ld)(float)x);
		if (x > -2147483649.0L && x < 2147483648.0L) toi = (toi ^ (uint32_t)(int)x) * 1099511628211ULL;
		if (x > -1.0L && x < 4294967296.0L) tou = (tou ^ (unsigned)x) * 1099511628211ULL;
		if (x > -9223372036854775809.0L && x < 9223372036854775808.0L) tol = (tol ^ (uint64_t)(long long)x) * 1099511628211ULL;
		if (x > -1.0L && x < 18446744073709551616.0L) toU = (toU ^ (unsigned long long)x) * 1099511628211ULL;
		uint64_t r = next();
		fromi = hash(fromi, (ld)(int)r);
		fromu = hash(fromu, (ld)(unsigned long long)(r * 0x9e3779b97f4a7c15ULL));
		volatile double vdbl = (double)((long long)r >> (r & 31)); /* gcc folds (ld)(double)ll to (ld)ll */
		fromd = hash(fromd, (ld)vdbl + (ld)(float)(unsigned)(r >> 7));
	}
	printf("%d %016llx %016llx %016llx %016llx\n", count, (unsigned long long)add, (unsigned long long)sub, (unsigned long long)mul, (unsigned long long)div);
	printf("%016llx %016llx %016llx %016llx\n", (unsigned long long)neg, (unsigned long long)cmp, (unsigned long long)tod, (unsigned long long)tof);
	printf("%016llx %016llx %016llx %016llx\n", (unsigned long long)toi, (unsigned long long)tou, (unsigned long long)tol, (unsigned long long)toU);
	printf("%016llx %016llx %016llx\n", (unsigned long long)fromi, (unsigned long long)fromu, (unsigned long long)fromd);
	return 0;
}
