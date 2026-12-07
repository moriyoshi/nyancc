/* Hosted 386 differential: the VLA and alloca programs of ../vla_body.h print
   through printf. Blocks come from glibc's posix_memalign and free. */
#define _GNU_SOURCE
#include <stdio.h>
#include <stdint.h>
#include <stddef.h>

static void put(unsigned long long v) { printf("%llx\n", v); }
static unsigned long long dbits(double d) {
	union { double d; unsigned long long u; } x;
	x.d = d;
	return x.u;
}
int run(void);

#include "vla_body.h"

int main(void) { return run(); }
