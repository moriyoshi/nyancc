package nyancc

// The differential corpus of the precise memory rule (setjmp_memory.go,
// docs/DESIGN-unwind.md 3.2). Every function returns a checksum of what it
// observed. The same text runs under the precise rule, under the blunt rule
// (SourceOptions.BluntReturnsTwiceMemory) and, when it is plain C, under
// gcc -O0, which keeps every local in memory and therefore gives each
// non-volatile local the value it had when the jump happened: the meaning nyancc
// chose for what C leaves indeterminate.

// returnsTwiceCPrelude is shared by the plain-C corpus and the generated
// programs. noise() and jumpn() burn callee-saved registers in the frames
// that a longjmp discards: if the setjmp function's register state were
// wrongly trusted, the discarded frames' register contents would leak in.
const returnsTwiceCPrelude = `
#include <setjmp.h>
#include <stdlib.h>
#include <string.h>
#include <ucontext.h>
static volatile int sink;
static int noise(int n) {
    int a = n * 3 + 1, b = n * 5 + 2, c = n * 7 + 3, d = n * 11 + 4, e = n * 13 + 5, f = n * 17 + 6, g = n * 19 + 7, h = n * 23 + 8;
    double u = n * 1.5, v = n * 2.5, w = n * 3.5;
    if (n > 0) sink += noise(n - 1);
    return a ^ b ^ c ^ d ^ e ^ f ^ g ^ h ^ sink ^ (int)(u + v + w);
}
static jmp_buf jb, jb2;
static void jumpn(jmp_buf *b, int depth, int v) {
    volatile int pad = depth * 2;
    sink += noise(depth + 2);
    if (depth > 0) jumpn(b, depth - 1, v); else longjmp(*b, v);
    sink += pad;
}
static void jump(int v) { jumpn(&jb, 3, v); }
static void bump(int *p) { *p += 100; sink += noise(2); }
static int mix(int h, long v) { return h * 31 + (int)v; }
static int mixd(int h, double v) { return h * 31 + (int)(v * 16.0); }
`

// returnsTwiceCorpus holds one function per case; the name starts with c<N>_.
const returnsTwiceCorpus = returnsTwiceCPrelude + `
enum colour { RED = 3, GREEN, BLUE };
struct pair { int a; double b; };

/* Objects set before the checkpoint and only read after it. */
int c01_unmodified(void) {
    int a = 11, b = 22; long c = 33; double d = 4.5; char *p = "hello"; unsigned short s = 65000;
    int h = 0;
    if (setjmp(jb) == 0) { sink += noise(4); jump(1); }
    h = mix(h, a); h = mix(h, b); h = mix(h, c); h = mixd(h, d); h = mix(h, p[1]); h = mix(h, s);
    return h;
}

/* A non-volatile local changed after the checkpoint and read after the jump. */
int c02_modified_after(void) {
    int x = 1, y = 2; int h = 0;
    if (setjmp(jb) == 0) { x = 10; sink += noise(3); y += 5; x += 7; jump(1); }
    h = mix(h, x); h = mix(h, y);
    return h;
}

int c03_double_modified(void) {
    double d = 1.25, e = 2.5; float f = 0.5f; int h = 0;
    if (setjmp(jb) == 0) { d *= 3; e = d + 1; sink += noise(2); f += 2; jump(1); }
    h = mixd(h, d); h = mixd(h, e); h = mixd(h, f);
    return h;
}

int c04_pointer_modified(void) {
    int arr[4] = {5, 6, 7, 8}; int *p = arr; int h = 0;
    if (setjmp(jb) == 0) { p += 2; sink += noise(2); p++; jump(1); }
    h = mix(h, *p); h = mix(h, p - arr);
    return h;
}

int c05_struct_and_array(void) {
    struct pair s = {1, 2.0}; int a[3] = {1, 2, 3}; int h = 0;
    if (setjmp(jb) == 0) { s.a = 9; s.b = 7.5; a[1] = 50; sink += noise(2); jump(1); }
    h = mix(h, s.a); h = mixd(h, s.b); h = mix(h, a[0] + a[1] * 10 + a[2] * 100);
    return h;
}

/* Parameters: one unmodified, one modified after the checkpoint. */
static int params_inner(int p, long q, double r, int *z) {
    int h = 0;
    if (setjmp(jb) == 0) { q += 4; r = r * 2; sink += noise(3); jump(1); }
    h = mix(h, p); h = mix(h, q); h = mixd(h, r); h = mix(h, *z);
    return h;
}
int c06_parameters(void) { int z = 77; return params_inner(5, 6, 1.5, &z); }

/* The checkpoint inside a loop: the counter and the sum change every turn. */
int c07_loop_counter(void) {
    int i, sum = 0, h = 0, rounds = 0;
    for (i = 0; i < 4; i++) {
        sum += i;
        if (setjmp(jb) == 0) { sum += 100; sink += noise(2); if (i % 2 == 0) jump(i + 1); }
        h = mix(h, sum); h = mix(h, i);
        rounds++;
    }
    return mix(h, rounds);
}

int c08_while_condition(void) {
    int n = 0, h = 0;
    while (setjmp(jb) == 0) { n++; h = mix(h, n); if (n < 5) jump(2); else break; }
    return mix(h, n);
}

/* switch on the result: values from the first path are read in the cases. */
int c09_switch(void) {
    int a = 3, b = 4, h = 0;
    switch (setjmp(jb)) {
    case 0: a = 30; sink += noise(2); jump(2);
    case 1: h = mix(h, 1000);
    case 2: h = mix(h, a); h = mix(h, b); break;
    default: h = mix(h, -1);
    }
    return h;
}

int c10_goto_retry(void) {
    int tries = 0, v = 5, h = 0;
retry:
    if (setjmp(jb) == 0) { tries++; v += tries; sink += noise(2); if (tries < 4) jump(1); }
    h = mix(h, tries); h = mix(h, v);
    if (tries < 6) { tries++; goto retry; }
    return h;
}

/* Address taken: a callee changes the object after the checkpoint. */
int c11_address_taken(void) {
    int x = 3, y = 4, h = 0;
    if (setjmp(jb) == 0) { bump(&x); sink += noise(2); jump(1); }
    h = mix(h, x); h = mix(h, y);
    return h;
}

int c12_pointer_alias(void) {
    int x = 3, y = 4, h = 0; int *p = &x;
    if (setjmp(jb) == 0) { *p = 50; y = 8; jump(1); }
    h = mix(h, x); h = mix(h, y);
    return h;
}

int c13_volatile(void) {
    volatile int v = 1; int plain = 2, h = 0;
    if (setjmp(jb) == 0) { v = 10; sink += noise(2); jump(1); }
    h = mix(h, v); h = mix(h, plain);
    return h;
}

/* Modified after the checkpoint but never read afterwards. */
int c14_dead_after(void) {
    int a = 1, b = 2, w = 0, h = 0, dead = 0;
    if (setjmp(jb) == 0) { dead = 3; dead += 4; w = 5; w += 2; sink += noise(2); jump(1); }
    w = 9;
    h = mix(h, a); h = mix(h, b); h = mix(h, w);
    return h;
}

/* A block that closes before the checkpoint, and one that opens after. */
int c15_blocks(void) {
    int h = 0, outer = 4;
    { int inner = 8; outer += inner; }
    if (setjmp(jb) == 0) {
        int later = 6; later += outer; outer = later; sink += noise(2);
        { int deeper = later * 2; outer += deeper; }
        jump(1);
    }
    h = mix(h, outer);
    { int after = outer + 1; h = mix(h, after); }
    return h;
}

int c16_sigsetjmp(void) {
    sigjmp_buf sb; int x = 3, y = 4, h = 0;
    if (sigsetjmp(sb, 0) == 0) { x = 31; sink += noise(2); siglongjmp(sb, 4); }
    h = mix(h, x); h = mix(h, y);
    if (sigsetjmp(sb, 1) == 0) { y = 41; siglongjmp(sb, 5); }
    return mix(mix(h, x), y);
}

/* The result of setjmp itself, reused across several returns. */
int c17_result_variable(void) {
    int r, total = 0, h = 0, seen = 0;
    r = setjmp(jb);
    total += r; seen++; h = mix(h, r);
    if (r < 5) jump(r + 1);
    return mix(mix(h, total), seen);
}

int c18_int_decl_result(void) {
    int count = 0, h = 0;
    int r = setjmp(jb);
    count++; h = mix(h, r);
    if (r < 3) jump(r + 1);
    return mix(h, count);
}

int c19_compound_ops(void) {
    int a = 5, b = 6, c = 7, d = 8, e = 9, h = 0;
    if (setjmp(jb) == 0) { a += 3; b++; --c; d <<= 2; e = (a, b) + e; jump(1); }
    h = mix(h, a); h = mix(h, b); h = mix(h, c); h = mix(h, d); h = mix(h, e);
    return h;
}

static int pass_through(int v) { return v; }
int c20_assign_in_expression(void) {
    int a = 1, b = 2, h = 0;
    if (setjmp(jb) == 0) { h = pass_through(a = 7) + (b = a + 2); sink += noise(2); jump(1); }
    h = mix(h, a); h = mix(h, b);
    return h;
}

static int param_write(int a, int b) {
    int h = 0;
    if (setjmp(jb) == 0) { a = a + 1; sink += noise(2); jump(1); }
    h = mix(h, a); h = mix(h, b);
    return h;
}
int c21_param_assigned(void) { return param_write(5, 9); }

int c22_two_checkpoints(void) {
    int a = 1, b = 2, c = 3, h = 0;
    if (setjmp(jb) == 0) { a = 10; if (setjmp(jb2) == 0) { b = 20; c = 30; jumpn(&jb2, 2, 1); } h = mix(h, b); b = 21; jumpn(&jb, 1, 1); }
    h = mix(h, a); h = mix(h, b); h = mix(h, c);
    return h;
}

/* More objects than registers: some change after the checkpoint, most do not. */
int c23_register_pressure(void) {
    int v0 = 1, v1 = 2, v2 = 3, v3 = 4, v4 = 5, v5 = 6, v6 = 7, v7 = 8, v8 = 9, v9 = 10, v10 = 11, v11 = 12;
    int v12 = 13, v13 = 14, v14 = 15, v15 = 16, v16 = 17, v17 = 18, v18 = 19, v19 = 20;
    double d0 = 1.5, d1 = 2.5, d2 = 3.5, d3 = 4.5, d4 = 5.5, d5 = 6.5, d6 = 7.5, d7 = 8.5, d8 = 9.5, d9 = 10.5;
    int h = 0;
    if (setjmp(jb) == 0) { v3 += 1000; v17 *= 3; d4 += 0.25; d9 = d0 + d1; sink += noise(3); jump(1); }
    h = mix(h, v0 + v1 + v2 + v3 + v4 + v5 + v6 + v7 + v8 + v9);
    h = mix(h, v10 + v11 + v12 + v13 + v14 + v15 + v16 + v17 + v18 + v19);
    h = mixd(h, d0 + d1 + d2 + d3 + d4 + d5 + d6 + d7 + d8 + d9);
    return h;
}

int c24_small_types(void) {
    char c = 'a'; unsigned char uc = 200; short s = -3; unsigned u = 4000000000u; long long ll = 1LL << 40;
    _Bool flag = 0; enum colour col = RED; int h = 0;
    if (setjmp(jb) == 0) { c++; uc += 100; s -= 4; u += 500000000u; ll += 5; flag = 1; col = BLUE; jump(1); }
    h = mix(h, c); h = mix(h, uc); h = mix(h, s); h = mix(h, (long)u); h = mix(h, (long)(ll >> 20)); h = mix(h, flag); h = mix(h, col);
    return h;
}

/* A write in a loop that holds the checkpoint, before the checkpoint's own line. */
int c25_loop_write_before(void) {
    int k = 0, acc = 7, h = 0;
    for (;;) {
        acc += k * 3;
        if (setjmp(jb) == 0) { k++; if (k < 4) jump(1); }
        h = mix(h, acc); h = mix(h, k);
        if (k >= 4) break;
        k++;
    }
    return h;
}

/* A write in the loop around the loop that holds the checkpoint. */
int c26_nested_loops(void) {
    int outer, inner, mark = 0, h = 0;
    for (outer = 0; outer < 3; outer++) {
        mark += 10;
        for (inner = 0; inner < 2; inner++) {
            if (setjmp(jb) == 0) { mark += inner; if (!inner) jump(1); }
            h = mix(h, mark);
        }
        mark += 1;
    }
    return mix(h, mark);
}

/* Locals written before a loop that does not contain the checkpoint. */
int c27_before_only(void) {
    int i, total = 0, h = 0, kept = 0;
    for (i = 0; i < 6; i++) { total += i; kept = total; }
    if (setjmp(jb) == 0) { sink += noise(3); jump(1); }
    h = mix(h, total); h = mix(h, kept); h = mix(h, i);
    return h;
}

/* Fall-through between cases after the checkpoint. */
int c28_switch_fallthrough(void) {
    int x = 1, y = 2, h = 0, sel = 0;
again:
    switch (sel) {
    case 0: if (setjmp(jb) == 0) { x = 5; sel = 1; jump(1); }
    case 1: y = 6; h = mix(h, x);
    case 2: h = mix(h, y); break;
    }
    if (sel == 1) { sel = 2; goto again; }
    return mix(h, x + y);
}

/* The checkpoint in a nested call chain of recursive frames. */
static int rec(int n) {
    int local = n * 2, h = 0;
    if (n == 0) return 1;
    jmp_buf b;
    if (setjmp(b) == 0) { local += n; jumpn(&b, 1, 1); }
    h = rec(n - 1);
    return mix(mix(h, local), n);
}
int c29_recursive(void) { return rec(5); }

int c30_char_array_and_string(void) {
    char buf[16] = "abc"; char *p = buf; int n = 3, h = 0;
    if (setjmp(jb) == 0) { buf[3] = 'd'; p++; n++; jump(1); }
    h = mix(h, buf[3]); h = mix(h, *p); h = mix(h, n); h = mix(h, strlen(buf));
    return h;
}

int c31_ternary_and_logic(void) {
    int a = 1, b = 0, c = 5, h = 0;
    if (setjmp(jb) == 0) { b = a ? 4 : 5; c = (a && b) ? c + 1 : c - 1; sink += noise(2); jump(1); }
    h = mix(h, a); h = mix(h, b); h = mix(h, c);
    return h;
}

int c32_do_while(void) {
    int n = 0, total = 0, h = 0;
    do {
        n++;
        if (setjmp(jb) == 0) { total += n * 2; if (n < 3) jump(1); }
        h = mix(h, total);
    } while (n < 5);
    return mix(h, n);
}

int c33_for_header(void) {
    int i = 0, h = 0, count = 0;
    for (i = 0; setjmp(jb) == 0; i++) { count++; h = mix(h, i); if (i < 3) jump(1); else break; }
    return mix(mix(h, i), count);
}

int c34_long_jump_value(void) {
    int a = 0, h = 0, r;
    r = setjmp(jb);
    if (r == 0) { a = 3; jump(7); }
    h = mix(h, r); h = mix(h, a);
    return h;
}

int c35_if_else_branches(void) {
    int a = 1, b = 2, c = 3, h = 0;
    if (setjmp(jb) == 0) { a = 5; jump(2); } else { b = a + 1; h = mix(h, b); }
    h = mix(h, a); h = mix(h, b); h = mix(h, c);
    return h;
}

int c36_getcontext(void) {
    ucontext_t uc; int x = 1, y = 2, n = 0, h = 0;
    getcontext(&uc);
    n++; x += n * 10; sink += noise(2);
    h = mix(h, x); h = mix(h, y);
    if (n < 4) setcontext(&uc);
    return mix(h, n);
}

static ucontext_t main_ctx, co_ctx;
static char co_stack[65536];
static int co_total;
static void co_body(void) {
    int local = 5;
    for (int i = 0; i < 3; i++) { local += i; co_total += local; swapcontext(&co_ctx, &main_ctx); }
}
int c37_swapcontext(void) {
    int h = 0, k, y = 7;
    co_total = 0;
    getcontext(&co_ctx);
    co_ctx.uc_stack.ss_sp = co_stack; co_ctx.uc_stack.ss_size = sizeof co_stack; co_ctx.uc_link = &main_ctx;
    makecontext(&co_ctx, co_body, 0);
    for (k = 0; k < 4; k++) { y += k; swapcontext(&main_ctx, &co_ctx); h = mix(h, co_total); h = mix(h, y); }
    return mix(h, k);
}

static int ctx_param(int p, double q, int untouched) {
    ucontext_t uc; int n = 0, h = 0;
    getcontext(&uc);
    n++; p += 3; q *= 2; sink += noise(2);
    h = mix(h, p); h = mixd(h, q); h = mix(h, untouched);
    if (n < 3) setcontext(&uc);
    return h;
}
int c38_context_parameters(void) { return ctx_param(1, 0.75, 42); }

/* Control moves to the first checkpoint, skips the second one, and jumps to
   the second one's old record: the write between them is after the jump. */
int c39_chain(void) {
    int x = 1, h = 0;
    volatile int stage = 0;
    if (setjmp(jb) == 0) { stage += 0; }
    x += 10;
    if (stage == 0) { if (setjmp(jb2) == 0) { stage = 1; } }
    h = mix(h, x);
    if (stage == 1) { stage = 2; jumpn(&jb, 1, 1); }
    if (stage == 2) { stage = 3; jumpn(&jb2, 1, 1); }
    return mix(h, stage);
}
/* The checkpoint is reached in the first iteration only; a later iteration
   changes objects written before it in the loop and jumps to the old record. */
int c40_conditional_in_loop(void) {
    int i, acc = 0, h = 0;
    volatile int stage = 0;
    for (i = 0; i < 4; i++) {
        acc += 10;
        if (i == 0) { if (setjmp(jb) == 0) stage = 1; }
        h = mix(h, acc);
        if (i == 2 && stage == 1) { stage = 2; jumpn(&jb, 1, 1); }
    }
    return mix(mix(h, acc), i);
}
`

// returnsTwiceUnwindPrelude is the shared text of the try corpus and its fuzzer.
const returnsTwiceUnwindPrelude = `
#include <stdlib.h>
#include <stdunwind.h>
unwind_tag(int) E;
unwind_tag(long) L;
static volatile int sink;
static int noise(int n) {
    int a = n * 3 + 1, b = n * 5 + 2, c = n * 7 + 3, d = n * 11 + 4, e = n * 13 + 5, f = n * 17 + 6, g = n * 19 + 7, h = n * 23 + 8;
    double u = n * 1.5, v = n * 2.5, w = n * 3.5;
    if (n > 0) sink += noise(n - 1);
    return a ^ b ^ c ^ d ^ e ^ f ^ g ^ h ^ sink ^ (int)(u + v + w);
}
static void thrower(int depth, int v) {
    sink += noise(depth + 1);
    if (depth > 0) thrower(depth - 1, v); else raise(&E, v);
}
static void thrower_l(int depth, long v) {
    sink += noise(depth + 1);
    if (depth > 0) thrower_l(depth - 1, v); else raise(&L, v);
}
static int mix(int h, long v) { return h * 31 + (int)v; }
static int mixd(int h, double v) { return h * 31 + (int)(v * 16.0); }
struct pair { int a; double b; };
static void bump(int *p) { *p += 100; sink += noise(2); }
`

// returnsTwiceUnwindCorpus covers try, raise and catch (nyancc only).
const returnsTwiceUnwindCorpus = returnsTwiceUnwindPrelude + `
int t01_unmodified(void) {
    int a = 3, b = 4; double d = 2.5; int h = 0;
    try { sink += noise(3); thrower(2, 9); } catch (&E, int v) { h = mix(h, v); h = mix(h, a); h = mix(h, b); h = mixd(h, d); }
    return mix(h, a + b);
}

int t02_modified_in_try(void) {
    int a = 3, b = 4; double d = 2.5; int h = 0;
    try { a = 30; d *= 2; sink += noise(3); b += a; thrower(2, 9); } catch (&E, int v) { h = mix(h, v); h = mix(h, a); h = mix(h, b); h = mixd(h, d); }
    return mix(mix(h, a), b);
}

int t03_modified_in_handler(void) {
    int a = 3, count = 0, h = 0;
    for (int i = 0; i < 3; i++) {
        try { a += i; thrower(i, i + 1); } catch (&E, int v) { count++; a += v; h = mix(h, a); }
        h = mix(h, count);
    }
    return mix(mix(h, a), count);
}

static int param_try(int p, int q, long wide) {
    int h = 0;
    try { q += 5; wide *= 3; thrower(1, p); } catch (&E, int v) { h = mix(h, v); h = mix(h, p); h = mix(h, q); h = mix(h, wide); }
    return h;
}
int t04_parameters(void) { return param_try(8, 9, 1000000000000L); }

int t05_catch_all_and_payload(void) {
    int a = 1, h = 0; long big = 5;
    try { big += 7; a++; thrower_l(2, 1234567890123L); }
    catch (&E, int v) { h = mix(h, 1); }
    catch (&L, long v) { h = mix(h, v); h = mix(h, a); h = mix(h, big); }
    return h;
}

int t06_nested_try(void) {
    int a = 1, b = 2, h = 0;
    try {
        a = 10;
        try { b = 20; thrower(1, 4); } catch (&E, int v) { h = mix(h, v); b += 1; thrower(0, 5); }
    } catch (&E, int v) { h = mix(h, v); h = mix(h, a); h = mix(h, b); }
    return h;
}

int t07_try_in_loop_with_break(void) {
    int a = 0, n = 0, h = 0;
    for (int i = 0; i < 6; i++) {
        a += 2;
        try { n++; if (i % 2) thrower(i, i); a += 100; } catch (&E, int v) { h = mix(h, v); h = mix(h, a); if (i > 3) break; }
    }
    return mix(mix(h, a), n);
}

int t08_try_with_defer_and_cleanup(void) {
    int a = 1, h = 0;
    {
        [[nyancc::defer]] { h = mix(h, a); }
        try { a = 5; thrower(1, 3); } catch (&E, int v) { a += v; }
    }
    return mix(h, a);
}

int t09_no_raise(void) {
    int a = 1, b = 2, h = 0;
    try { a = 7; b += a; } catch (&E, int v) { h = 99; }
    return mix(mix(h, a), b);
}

int t10_pointer_modified(void) {
    int arr[5] = {1, 2, 3, 4, 5}; int *p = arr; int h = 0;
    try { p += 3; sink += noise(2); thrower(1, 2); } catch (&E, int v) { h = mix(h, *p); h = mix(h, p - arr); }
    return h;
}
`
