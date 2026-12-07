/* Hosted 386: signal masks, libc's longjmp called on a nyancc buffer, a
   libc buffer given to nyancc's longjmp, a stale buffer, threads' buffers.
   The gcc half is setjmp_gcc.c. Argument 1 selects a failing case. */
#define _GNU_SOURCE
#include <setjmp.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

void gcc_jump(void *env, int value);
void gcc_setjmp_then_call(void (*f)(void *), void *);
int gcc_self_jump(void);
int gcc_jump_over(void (*callback)(void *));
void gcc_native_jump(void *env);

static void release(int *p) { printf("release %d\n", *p); }
static void scoped_callback(void *env) {
	int x __attribute__((cleanup(release))) = 1;
	gcc_native_jump(env); /* a libc jump out of a function with a clean-up scope */
	x = 2;
}
static void plain_callback(void *env) { gcc_native_jump(env); }

static sigjmp_buf sb;
static jmp_buf jb;
static jmp_buf saved_stale;

static int blocked(int sig) {
	sigset_t cur;
	sigprocmask(SIG_BLOCK, NULL, &cur);
	return sigismember(&cur, sig);
}

static void mask_cases(void) {
	sigset_t set;
	sigemptyset(&set);
	sigaddset(&set, SIGUSR1);
	/* saved with the mask: SIGUSR1 unblocked at the save */
	if (sigsetjmp(sb, 1) == 0) {
		sigprocmask(SIG_BLOCK, &set, NULL);
		printf("blocked before jump: %d\n", blocked(SIGUSR1));
		siglongjmp(sb, 1);
	}
	printf("after saved-mask jump: %d\n", blocked(SIGUSR1));
	/* saved without the mask: the block stays */
	if (sigsetjmp(sb, 0) == 0) {
		sigprocmask(SIG_BLOCK, &set, NULL);
		siglongjmp(sb, 1);
	}
	printf("after plain jump: %d\n", blocked(SIGUSR1));
	sigprocmask(SIG_UNBLOCK, &set, NULL);
}

static void from_gcc(void) {
	int r = setjmp(jb);
	if (r == 0) {
		gcc_jump(jb, 9); /* libc's longjmp, interposed by the nyancc definition */
		printf("not reached\n");
	}
	printf("libc longjmp on a nyancc buffer: %d\n", r);
}

static int cmp(const void *a, const void *b) {
	if (*(const int *)a == 5) longjmp(jb, 77); /* nyancc's longjmp out of glibc's qsort */
	return *(const int *)a - *(const int *)b;
}

static void out_of_qsort(void) {
	int v[8] = {8, 7, 6, 5, 4, 3, 2, 1};
	int r = setjmp(jb);
	if (r == 0) qsort(v, 8, sizeof v[0], cmp);
	printf("longjmp out of qsort: %d\n", r);
}

static void make_stale(void) { if (setjmp(saved_stale) == 0) return; }

static void libc_buffer(void *env) { longjmp(*(jmp_buf *)env, 1); }

int main(int argc, char **argv) {
	int which = argc > 1 ? atoi(argv[1]) : 0;
	switch (which) {
	case 1: /* the function that called setjmp has returned */
		make_stale();
		longjmp(saved_stale, 1);
	case 2: /* a buffer filled by libc's setjmp, nyancc's longjmp */
		gcc_setjmp_then_call(libc_buffer, NULL);
		return 0;
	case 5: /* a libc jump that would skip a clean-up scope: refused */
		printf("%d\n", gcc_jump_over(scoped_callback));
		return 0;
	case 6: /* a libc jump over frames without scopes: allowed */
		printf("%d\n", gcc_jump_over(plain_callback));
		return 0;
	case 3: { /* an arbitrary buffer */
		jmp_buf junk;
		memset(junk, 0x5a, sizeof junk);
		longjmp(junk, 1);
	}
	}
	printf("libc buffer, libc longjmp: %d\n", gcc_self_jump());
	mask_cases();
	from_gcc();
	out_of_qsort();
	return 0;
}
