/* User contexts on 386: coroutines on stacks of the program's own. The program
   prints through put(); the freestanding build (no libc) is compared with the
   output of the hosted gcc -m32 build (glibc's contexts). */
#include <ucontext.h>

static ucontext_t main_ctx, co_a, co_b, once;
static _Alignas(16) unsigned char stack_a[32768];
static _Alignas(16) unsigned char stack_b[32768];
static _Alignas(16) unsigned char stack_c[32768];

static int step;
static int log_[64], nlog;
static void note(int v) { if (nlog < 64) log_[nlog++] = v; }

static void body_a(void) {
    for (int i = 0; i < 3; i++) {
        note(100 + i);
        swapcontext(&co_a, &co_b);
    }
    note(199);
}

static void body_b(void) {
    for (int i = 0; i < 3; i++) {
        note(200 + i);
        swapcontext(&co_b, &co_a);
    }
    note(299);
}

static void ping_pong(void) {
    getcontext(&co_a);
    co_a.uc_stack.ss_sp = stack_a;
    co_a.uc_stack.ss_size = sizeof stack_a;
    co_a.uc_link = &main_ctx;
    makecontext(&co_a, body_a, 0);
    getcontext(&co_b);
    co_b.uc_stack.ss_sp = stack_b;
    co_b.uc_stack.ss_size = sizeof stack_b;
    co_b.uc_link = &main_ctx;
    makecontext(&co_b, body_b, 0);
    swapcontext(&main_ctx, &co_a);
    note(1);
}

static void with_args(int a, int b, int c, int d, int e, int f) {
    note(a); note(b); note(c); note(d); note(e); note(f);
}

static void args_demo(void) {
    ucontext_t c;
    getcontext(&c);
    c.uc_stack.ss_sp = stack_c;
    c.uc_stack.ss_size = sizeof stack_c;
    c.uc_link = &main_ctx;
    makecontext(&c, (void (*)(void))with_args, 6, 11, -22, 33, -44, 55, 66);
    swapcontext(&main_ctx, &c);
    note(2);
}

static int self_resume_count;
static void getcontext_loop(void) {
    volatile int n = 0;
    getcontext(&once);
    n++;
    self_resume_count = n;
    if (n < 5) setcontext(&once);
    note(300 + n);
}

static void deep(int n) {
    volatile char pad[200];
    pad[0] = (char)n;
    if (n == 0) { note(400); swapcontext(&co_a, &main_ctx); note(401); return; }
    deep(n - 1);
    note(500 + pad[0]);
}

static void deep_body(void) { deep(4); }

static void recurse_in_context(void) {
    getcontext(&co_a);
    co_a.uc_stack.ss_sp = stack_a;
    co_a.uc_stack.ss_size = sizeof stack_a;
    co_a.uc_link = &main_ctx;
    makecontext(&co_a, deep_body, 0);
    swapcontext(&main_ctx, &co_a);
    note(3);
    swapcontext(&main_ctx, &co_a);
    note(4);
}

static double fp_body_result;
static void fp_body(void) {
    double x = 1.25;
    for (int i = 0; i < 4; i++) { x = x * 2 + 0.5; swapcontext(&co_a, &main_ctx); }
    fp_body_result = x;
}

static void fp_demo(void) {
    getcontext(&co_a);
    co_a.uc_stack.ss_sp = stack_a;
    co_a.uc_stack.ss_size = sizeof stack_a;
    co_a.uc_link = &main_ctx;
    makecontext(&co_a, fp_body, 0);
    double y = 3.0;
    for (int i = 0; i < 5; i++) { y = y + 1.5; swapcontext(&main_ctx, &co_a); }
    note((int)(fp_body_result * 100));
    note((int)(y * 10));
}

int run(void) {
    ping_pong();
    args_demo();
    getcontext_loop();
    recurse_in_context();
    fp_demo();
    put(sizeof(ucontext_t));
    put((unsigned)nlog);
    for (int i = 0; i < nlog; i++) put((unsigned)log_[i]);
    return 0;
}
