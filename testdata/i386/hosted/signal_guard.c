/* Hosted 386: the run-time half of the async-signal-safety guard
   (library/signal.c, bound to signal and sigaction on every hosted target).
   A handler runs behind nyancc's entry thunk, which restores errno; a handler
   that reaches a function that is not async-signal-safe through a pointer
   stops the program. Not a gcc differential: gcc has neither. */
#define _GNU_SOURCE
#include <errno.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

static volatile sig_atomic_t got;
static int (*volatile fp)(const char *) = puts;

static void handler(int sig) {
	got = sig;
	errno = 99;
	write(1, "[handler]", 9);
}

static void bad(int sig) { fp("not safe"); }

int main(int argc, char **argv) {
	signal(SIGUSR1, handler);
	errno = 7;
	raise(SIGUSR1);
	printf("back %d %d\n", (int)got, errno);
	fflush(stdout);
	if (argc > 1) {
		signal(SIGUSR2, bad);
		raise(SIGUSR2);
		puts("survived");
	}
	return 0;
}
