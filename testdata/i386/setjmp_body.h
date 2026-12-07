/* setjmp and longjmp on 386: the program prints through put(). Included by the
   freestanding program (setjmp.c, which has no libc) and the hosted one. */
#include <setjmp.h>

static jmp_buf env, other;
static int trail;

static int fall(int n) {
    if (n == 0) longjmp(env, 7);
    return fall(n - 1) + 1;
}

static int zero_becomes_one(void) {
    jmp_buf b;
    int r = setjmp(b);
    if (r == 0) longjmp(b, 0);
    return r;
}

static int values(void) {
    jmp_buf b;
    int sum = 0;
    volatile int round = 0;
    int r = setjmp(b);
    sum += r;
    if (round < 5) { round++; longjmp(b, round * 100 - 7); }
    return sum;
}

static void deep(int n, jmp_buf b) {
    volatile char pad[64];
    pad[0] = (char)n;
    if (n == 0) longjmp(b, (int)(unsigned char)pad[0] + 42);
    deep(n - 1, b);
    pad[1] = 1; /* not reached */
}

static int across(void) {
    jmp_buf b;
    int r = setjmp(b);
    if (r == 0) deep(30, b);
    return r;
}

static int locals(void) {
    jmp_buf b;
    int a = 1;
    volatile int v = 2;
    long long big = 0x100000000LL;
    double d = 1.5;
    int r = setjmp(b);
    if (r == 0) {
        a = 10; v = 20; big = 0x300000005LL; d = 2.5;
        longjmp(b, 1);
    }
    /* an object not volatile and modified after the setjmp is indeterminate in C; v is not */
    return v + r;
}

static int loopjump(int n) {
    jmp_buf b;
    volatile int count = 0;
    int r = setjmp(b);
    count++;
    if (count < n) longjmp(b, r + 1);
    return count;
}

static int vla_frame(int n) {
    jmp_buf b;
    volatile int result = 0;
    if (setjmp(b) == 0) {
        int a[n];
        for (int i = 0; i < n; i++) a[i] = i;
        result = a[n - 1];
        longjmp(b, 1);
    }
    return result;
}

static int nested(void) {
    jmp_buf outer, inner;
    volatile int path = 0;
    if (setjmp(outer) == 0) {
        path += 1;
        if (setjmp(inner) == 0) {
            path += 10;
            longjmp(outer, 2);
        }
        path += 100; /* not reached */
    } else {
        path += 1000;
    }
    return path;
}

static int through_callback(int (*f)(int), int n) { return f(n) + 1; }
static int thrower(int n) { if (n > 2) longjmp(other, n); return n; }
static int callback_jump(void) {
    int r = setjmp(other);
    if (r == 0) return through_callback(thrower, 9);
    return r + 1000;
}

static int sigjump(void) {
    sigjmp_buf b;
    volatile int n = 0;
    int r = sigsetjmp(b, 1);
    if (r == 0) { n = 5; siglongjmp(b, 3); }
    int r2;
    {
        sigjmp_buf c;
        r2 = sigsetjmp(c, 0);
        if (r2 == 0) siglongjmp(c, 4);
    }
    return r * 100 + r2 + n;
}

static unsigned char saved[sizeof(jmp_buf)];

int run(void) {
    put(sizeof(jmp_buf));
    put(sizeof(sigjmp_buf));
    int r = setjmp(env);
    if (r == 0) { trail = 1; put(fall(6)); }
    put((unsigned)r);
    put((unsigned)trail);
    put((unsigned)zero_becomes_one());
    put((unsigned)values());
    put((unsigned)across());
    put((unsigned)locals());
    put((unsigned)loopjump(1));
    put((unsigned)loopjump(50000));
    put((unsigned)vla_frame(500));
    put((unsigned)nested());
    put((unsigned)callback_jump());
    put((unsigned)sigjump());
    (void)saved;
    return 0;
}
