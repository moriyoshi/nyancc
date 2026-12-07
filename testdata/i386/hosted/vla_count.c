/* Hosted 386: which VLAs and alloca blocks reach the allocator, and that
   every one is released. counts() is in vla_count_wrap.c, which wraps
   posix_memalign and free (-Wl,--wrap) with counters. */
#define _GNU_SOURCE
#include <stdio.h>
#include <stdint.h>
#include <stddef.h>

void counts(long *allocs, long *frees, long *live, long *misaligned);

static long a0, f0;
static void begin(void) { long l, m; counts(&a0, &f0, &l, &m); }
static void report(const char *what) {
	long a, f, l, m;
	counts(&a, &f, &l, &m);
	printf("%-28s allocs %ld frees %ld live %ld misaligned %ld\n", what, a - a0, f - f0, l, m);
}

static int small_vla(int n) { int a[n]; a[0] = 1; a[n - 1] = 2; return a[0] + a[n - 1]; }
static int big_vla(int n) { int a[n]; a[0] = 1; a[n - 1] = 2; return a[0] + a[n - 1]; }
static int over_aligned_vla(int n) { _Alignas(64) char a[n]; a[0] = 1; return a[0] + (int)(((uintptr_t)a & 63) == 0); }
static int two_big(int n) { char a[n]; char b[n + 1]; a[0] = 1; b[0] = 2; return a[0] + b[0]; }
static int loop_big(int n) {
	int s = 0;
	for (int i = 0; i < n; i++) { char a[1000 + i]; a[0] = (char)i; s += a[0]; if (i == 7) break; if (i % 2) continue; }
	return s;
}
static int goto_out(int n) {
	{
		char a[n];
		a[0] = 5;
		if (a[0] == 5) goto out;
	}
	return 0;
out:
	return 1;
}
static int return_inside(int n) { for (;;) { char a[n]; a[0] = 3; if (a[0]) return a[0]; } }
static int alloca_small(void) { char *p = __builtin_alloca(100); char *q = __builtin_alloca(200); p[0] = 1; q[0] = 2; return p[0] + q[0]; }
static int alloca_large(int n) { char *p = __builtin_alloca(n); char *q = __builtin_alloca(n); p[0] = 1; q[0] = 2; return p[0] + q[0]; }
static int alloca_mixed(int n) { char *p = __builtin_alloca(300); char *q = __builtin_alloca(n); char *r = __builtin_alloca(300); p[0] = q[0] = r[0] = 1; return p[0] + q[0] + r[0]; }
static int alloca_loop(int n) { int s = 0; for (int i = 0; i < n; i++) { char *p = __builtin_alloca(40); p[0] = (char)i; s += p[0]; } return s; }
static int alloca_aligned(void) { char *p = __builtin_alloca_with_align(1000, 1024); p[0] = 1; return p[0] + (int)(((uintptr_t)p & 127) == 0); }
static int recursive(int n) { if (n == 0) return 0; char a[n + 400]; a[0] = (char)n; return a[0] + recursive(n - 1); }

int main(void) {
	begin(); small_vla(10); small_vla(64); report("small VLA");
	begin(); big_vla(65); report("VLA of 260 bytes");
	begin(); big_vla(100000); report("VLA of 400000 bytes");
	begin(); over_aligned_vla(10); report("VLA aligned to 64");
	begin(); two_big(5000); report("two big VLAs");
	begin(); loop_big(20); report("loop with break");
	begin(); goto_out(5000); report("goto out of a VLA scope");
	begin(); return_inside(5000); report("return inside a VLA scope");
	begin(); alloca_small(); report("alloca 300 bytes");
	begin(); alloca_large(1000); report("alloca 2 x 1000 bytes");
	begin(); alloca_mixed(5000); report("alloca mixed");
	begin(); alloca_loop(100); report("alloca 100 x 40 bytes");
	begin(); alloca_aligned(); report("alloca aligned to 1024");
	begin(); recursive(50); report("recursion");
	printf("results %d %d %d %d\n", over_aligned_vla(3), alloca_aligned(), goto_out(7), return_inside(3));
	return 0;
}
