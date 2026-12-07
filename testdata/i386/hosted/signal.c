/* Hosted 386 differential: signal, raise, sigaction, sigprocmask, a handler
   that runs on glibc's signal frame. */
#define _POSIX_C_SOURCE 200809L
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include <errno.h>

static volatile sig_atomic_t hits, last_signal, info_code, saw_info;

static void handler(int sig) {
	hits++;
	last_signal = sig;
}

static void action(int sig, siginfo_t *info, void *context) {
	(void)context;
	hits += 10;
	last_signal = sig;
	info_code = info->si_code;
	saw_info = info->si_signo == sig && info->si_pid == getpid();
}

int main(void) {
	void (*old)(int) = signal(SIGUSR1, handler);
	printf("signal old default %d\n", old == SIG_DFL);
	{ int rc = raise(SIGUSR1); printf("raise %d hits %d last %d\n", rc, (int)hits, (int)last_signal); }
	old = signal(SIGUSR1, SIG_IGN);
	printf("previous handler restored %d\n", old == handler);
	raise(SIGUSR1);
	printf("ignored hits %d\n", (int)hits);
	signal(SIGUSR1, SIG_DFL);

	struct sigaction sa, prev;
	memset(&sa, 0, sizeof sa);
	sa.sa_sigaction = action;
	sa.sa_flags = SA_SIGINFO;
	sigemptyset(&sa.sa_mask);
	printf("sigaction %d\n", sigaction(SIGUSR2, &sa, NULL));
	kill(getpid(), SIGUSR2);
	printf("hits %d last %d code %d info %d\n", (int)hits, (int)last_signal, (int)info_code, (int)saw_info);
	{ int rc = sigaction(SIGUSR2, NULL, &prev); printf("query %d flags %d\n", rc, (prev.sa_flags & SA_SIGINFO) != 0); }

	sigset_t block, pending, old_mask;
	sigemptyset(&block);
	sigaddset(&block, SIGUSR2);
	printf("sigismember %d %d\n", sigismember(&block, SIGUSR2), sigismember(&block, SIGUSR1));
	sigprocmask(SIG_BLOCK, &block, &old_mask);
	int before = hits;
	raise(SIGUSR2);
	sigpending(&pending);
	printf("blocked: hits unchanged %d pending %d\n", hits == before, sigismember(&pending, SIGUSR2));
	sigprocmask(SIG_SETMASK, &old_mask, NULL);
	printf("delivered: hits %d\n", (int)hits - before);

	/* a handler that leaves with siglongjmp is not covered here: setjmp is
	   not implemented for 386 yet. */
	{ int bad = signal(SIGKILL, handler) == SIG_ERR; printf("bad signal %d %d\n", bad, errno == EINVAL); }
	return 0;
}
