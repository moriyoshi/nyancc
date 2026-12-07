/* The gcc -m32 half of setjmp_more.c: libc's setjmp and longjmp. */
#include <setjmp.h>
#include <stddef.h>

void gcc_jump(void *env, int value) { longjmp(*(jmp_buf *)env, value); }

static jmp_buf mine;
void gcc_setjmp_then_call(void (*f)(void *), void *unused) {
	(void)unused;
	if (setjmp(mine) == 0) f(&mine);
}

/* A jump entirely in gcc code reaches nyancc's interposed longjmp, which
   forwards a libc buffer to libc's. */
int gcc_self_jump(void) {
	jmp_buf b;
	int r = setjmp(b);
	if (r == 0) longjmp(b, 31);
	return r;
}

/* A libc jump over nyancc frames: the callback is nyancc code with a clean-up
   scope (case 5: the jump would skip it) or without one (case 6). */
int gcc_jump_over(void (*callback)(void *)) {
	jmp_buf b;
	int r = setjmp(b);
	if (r == 0) callback(&b);
	return r;
}
void gcc_native_jump(void *env) { longjmp(*(jmp_buf *)env, 41); }
