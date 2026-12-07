/* Hosted 386: the signal mask across contexts, and the fail-stop checks.
   Argument 1 selects a failing case. */
#define _GNU_SOURCE
#include <setjmp.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <ucontext.h>

static ucontext_t main_ctx, co, saved;
static _Alignas(16) unsigned char stack[16384];
static _Alignas(16) unsigned char small[1024];
static jmp_buf jb;

static int blocked(int sig) {
	sigset_t cur;
	sigprocmask(SIG_BLOCK, NULL, &cur);
	return sigismember(&cur, sig);
}

static void body(void) { printf("in context, USR1 blocked: %d\n", blocked(SIGUSR1)); }
static void jumper(void) { longjmp(jb, 1); }

int main(int argc, char **argv) {
	int which = argc > 1 ? atoi(argv[1]) : 0;
	sigset_t set;
	sigemptyset(&set);
	sigaddset(&set, SIGUSR1);
	switch (which) {
	case 1: /* resuming a finished context */
		getcontext(&co);
		co.uc_stack.ss_sp = stack;
		co.uc_stack.ss_size = sizeof stack;
		co.uc_link = &main_ctx;
		makecontext(&co, body, 0);
		swapcontext(&main_ctx, &co);
		setcontext(&co);
		return 0;
	case 2: /* a stack that is too small */
		getcontext(&co);
		co.uc_stack.ss_sp = small;
		co.uc_stack.ss_size = sizeof small;
		makecontext(&co, body, 0);
		return 0;
	case 3: /* longjmp to a buffer saved in another context */
		getcontext(&co);
		co.uc_stack.ss_sp = stack;
		co.uc_stack.ss_size = sizeof stack;
		co.uc_link = &main_ctx;
		makecontext(&co, jumper, 0);
		if (setjmp(jb) == 0) swapcontext(&main_ctx, &co);
		return 0;
	case 4: /* a zeroed context */
		setcontext(&saved);
		return 0;
	}
	/* The mask is saved by getcontext and restored by setcontext. */
	volatile int once = 0;
	getcontext(&saved);
	if (!once) {
		once = 1;
		sigprocmask(SIG_BLOCK, &set, NULL);
		printf("blocked before setcontext: %d\n", blocked(SIGUSR1));
		setcontext(&saved);
	}
	printf("after setcontext: %d\n", blocked(SIGUSR1));
	/* A context made while USR1 is blocked starts with it blocked. */
	sigprocmask(SIG_BLOCK, &set, NULL);
	getcontext(&co);
	co.uc_stack.ss_sp = stack;
	co.uc_stack.ss_size = sizeof stack;
	co.uc_link = &main_ctx;
	makecontext(&co, body, 0);
	sigprocmask(SIG_UNBLOCK, &set, NULL);
	swapcontext(&main_ctx, &co);
	printf("back in main, USR1 blocked: %d\n", blocked(SIGUSR1));
	return 0;
}
