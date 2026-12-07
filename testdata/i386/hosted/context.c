/* Hosted 386 differential: user contexts, printing through printf. */
#define _GNU_SOURCE
#include <stdio.h>
#include <stdint.h>
static void put(unsigned long long v) { printf("%llx\n", v); }
int run(void);
#include "context_body.h"
int main(void) { return run(); }
