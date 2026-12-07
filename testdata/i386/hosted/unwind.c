/* Hosted 386: the unwind chain, printing through printf (the output is that of
   the same source built for another target). */
#define _GNU_SOURCE
#include <stdio.h>
#include <stdlib.h>
#include <stdint.h>
static void put(unsigned long long v) { printf("%llx\n", v); }
int run(void);
#include "unwind_body.h"
int main(void) { return run(); }
