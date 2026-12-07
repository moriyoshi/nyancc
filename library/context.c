/* Library half of nyancc's user contexts (docs/DESIGN-unwind.md, 3.3).
   getcontext and swapcontext are compiler built-ins on nyanjit's checkpoint
   operation: they call __nyancc_getcontext_enter to fill in the header of the
   ucontext_t and fetch the resume key, then checkpoint the record at the
   start of uc_mcontext in the caller's frame (swapcontext goes on to call
   __nyancc_context_switch).  setcontext and makecontext are ordinary functions
   here; makecontext prepares a nyanjit "start" record, so a context made by
   makecontext and one saved by getcontext are the same kind of object.

   A context owns three things beside the machine state: the chain of
   unwind records that live on its stack (library/unwind.c; the head, the
   highest record address and the stack identity and range are saved and
   installed on every switch), the stack range, and, unless the program was
   built with -fucontext-no-sigmask, the signal mask.

   Every failed check writes one line to standard error with raw system calls
   and raises SIGABRT.  Nothing here continues after a detected inconsistency.

   The resume key is a process-wide secret made lazily from getrandom (never
   zero), a second one beside setjmp's.  */
#include <stdarg.h>
#include <stdatomic.h>
#include <ucontext.h>
#ifndef NYANCC_FREESTANDING
#include <stdlib.h>
#endif

long __nyancc_syscall(long, long, long, long, long, long);
[[noreturn]] void __nyancc_resume(void *, long, unsigned long);
/* The calling function's canonical frame address: the stack pointer its caller
   had at the call (a built-in of the compiler). */
unsigned long __nyancc_frame_address(void);

/* A pointer-sized word of the chain state kept in a context. */
#ifdef __ILP32__
typedef unsigned int jword;
#else
typedef unsigned long long jword;
#endif
struct __nyancc_ctx_state {
    jword head, hi, state, id, lo, top;
};
void __nyancc_ctx_get(struct __nyancc_ctx_state *);
void __nyancc_ctx_set(const struct __nyancc_ctx_state *);
void __nyancc_ctx_boundary(void *, const char *);
void __nyancc_chain_check(jword head, jword state);

#if defined(__ILP32__)
#define NYANCC_SYS_WRITE 4
#define NYANCC_SYS_RT_SIGPROCMASK 175
#define NYANCC_SYS_GETPID 20
#define NYANCC_SYS_GETTID 224
#define NYANCC_SYS_TGKILL 270
#define NYANCC_SYS_EXIT_GROUP 252
#define NYANCC_SYS_GETRANDOM 355
#elif defined(__NYANCC_LONG_DOUBLE_BINARY128__)
#define NYANCC_SYS_WRITE 64
#define NYANCC_SYS_EXIT_GROUP 94
#define NYANCC_SYS_TGKILL 131
#define NYANCC_SYS_RT_SIGPROCMASK 135
#define NYANCC_SYS_GETPID 172
#define NYANCC_SYS_GETTID 178
#define NYANCC_SYS_GETRANDOM 278
#else
#define NYANCC_SYS_WRITE 1
#define NYANCC_SYS_RT_SIGPROCMASK 14
#define NYANCC_SYS_GETPID 39
#define NYANCC_SYS_GETTID 186
#define NYANCC_SYS_TGKILL 234
#define NYANCC_SYS_EXIT_GROUP 231
#define NYANCC_SYS_GETRANDOM 318
#endif

#ifdef __ILP32__
#define NYANCC_CONTEXT_MAGIC 0x6374786eUL /* 32 bits: the word of the target */
#else
#define NYANCC_CONTEXT_MAGIC 0x6a616f7563747878UL
#endif
#define NYANCC_SIGABRT 6
#define NYANCC_EINTR 4

#define CTX_MADE 1UL
#define CTX_SAVED 2UL
#define CTX_FINISHED 3UL
#define CTX_RUNNING 4UL

static unsigned long sys(long number, long a, long b, long c, long d) {
    return __nyancc_syscall(number, a, b, c, d, 0);
}

[[noreturn]] static void fatal(const char *message) {
    const char *prefix = "nyancc: ucontext: ";
    unsigned long n = 0, p = 0;
    while (prefix[p])
        p++;
    while (message[n])
        n++;
    char line[400];
    unsigned long length = 0;
    for (unsigned long i = 0; i < p && length < sizeof line; i++)
        line[length++] = prefix[i];
    for (unsigned long i = 0; i < n && length < sizeof line; i++)
        line[length++] = message[i];
    sys(NYANCC_SYS_WRITE, 2, (long)line, (long)length, 0);
#ifdef __ILP32__
    unsigned long long abort_bit = 1ULL << (NYANCC_SIGABRT - 1); /* the kernel reads eight bytes */
#else
    unsigned long abort_bit = 1UL << (NYANCC_SIGABRT - 1);
#endif
    sys(NYANCC_SYS_RT_SIGPROCMASK, 1, (long)&abort_bit, 0, 8); /* SIG_UNBLOCK */
    long pid = (long)sys(NYANCC_SYS_GETPID, 0, 0, 0, 0);
    long tid = (long)sys(NYANCC_SYS_GETTID, 0, 0, 0, 0);
    sys(NYANCC_SYS_TGKILL, pid, tid, NYANCC_SIGABRT, 0);
    for (;;)
        sys(NYANCC_SYS_EXIT_GROUP, 134, 0, 0, 0);
}

static atomic_ulong context_key_slot;

/* Lazy initialisation with an atomic once, as setjmp's key: racing threads
   each draw a value and the first compare-and-swap wins.  Never zero, no weak
   fallback. */
static unsigned long make_key(atomic_ulong *slot) {
    unsigned long key = 0;
    for (;;) {
        long got = (long)sys(NYANCC_SYS_GETRANDOM, (long)&key, sizeof key, 0, 0);
        if (got == (long)sizeof key && key != 0)
            break;
        if (got < 0 && got != -NYANCC_EINTR)
            fatal("getrandom failed, cannot make the resume key\n");
        key = 0;
    }
    unsigned long expected = 0;
    if (atomic_compare_exchange_strong(slot, &expected, key))
        return key;
    return expected;
}

static unsigned long context_key(void) {
    unsigned long key = atomic_load_explicit(&context_key_slot, memory_order_acquire);
    return key ? key : make_key(&context_key_slot);
}

#ifdef NYANCC_I386_FREESTANDING
static unsigned char thread_token; /* one thread of control, no thread-local storage */
#else
static _Thread_local unsigned char thread_token;
#endif

static unsigned long thread_id(void) {
    return (unsigned long)&thread_token;
}

/* The signal mask: POSIX says a switch saves and restores it, which costs a
   system call each way.  -fucontext-no-sigmask defines NYANCC_UCONTEXT_NO_SIGMASK
   for this file and skips both; uc_sigmask is then unspecified.  glibc keeps
   signals 32 and 33 for itself; leave them out, as setjmp's buffer does. */
#ifndef NYANCC_UCONTEXT_NO_SIGMASK
static void save_mask(ucontext_t *u) {
#ifdef __ILP32__
    unsigned long long mask = 0;
#else
    unsigned long mask = 0;
#endif
    if ((long)sys(NYANCC_SYS_RT_SIGPROCMASK, 0, 0, (long)&mask, 8) != 0) /* query only */
        fatal("cannot read the signal mask\n");
#ifdef __ILP32__
    for (int i = 2; i < 32; i++)
        u->uc_sigmask.__val[i] = 0;
    mask &= ~((1ULL << 31) | (1ULL << 32));
    u->uc_sigmask.__val[0] = (unsigned long)mask; /* a word is half of the kernel's mask */
    u->uc_sigmask.__val[1] = (unsigned long)(mask >> 32);
#else
    for (int i = 1; i < 16; i++)
        u->uc_sigmask.__val[i] = 0;
    u->uc_sigmask.__val[0] = mask & ~((1UL << 31) | (1UL << 32));
#endif
}

static void restore_mask(const ucontext_t *u) {
#ifdef __ILP32__
    unsigned long long mask = u->uc_sigmask.__val[0] | (unsigned long long)u->uc_sigmask.__val[1] << 32;
#else
    unsigned long mask = u->uc_sigmask.__val[0];
#endif
    if ((long)sys(NYANCC_SYS_RT_SIGPROCMASK, 2, (long)&mask, 0, 8) != 0) /* SIG_SETMASK */
        fatal("cannot restore the signal mask\n");
}
#else
static void save_mask(ucontext_t *u) { (void)u; }
static void restore_mask(const ucontext_t *u) { (void)u; }
#endif

static void check_header(const ucontext_t *u) {
    if (!u)
        fatal("null context pointer\n");
    const struct __nyancc_mcontext *m = &u->uc_mcontext;
    if (m->__magic != (NYANCC_CONTEXT_MAGIC ^ (unsigned long)u))
        fatal("the context was not filled in by nyancc's getcontext, swapcontext or makecontext (a context made by the C library cannot be used here, and a ucontext_t must not be copied)\n");
    if (m->__thread != thread_id())
        fatal("the context was saved on another thread or program (a context is bound to its thread)\n");
}

/* The built-ins getcontext and swapcontext call this with the context they
   save into and the address of a word in their own frame; the returned key
   goes to the checkpoint of uc_mcontext.__record. */
unsigned long __nyancc_getcontext_enter(ucontext_t *u, void *marker) {
    unsigned long key = context_key();
    if (!u)
        fatal("getcontext or swapcontext: null context pointer\n");
    struct __nyancc_ctx_state cur;
    __nyancc_ctx_get(&cur);
    unsigned long sp = (unsigned long)marker;
    if (cur.lo != 0 && (sp < cur.lo || sp >= cur.top))
        fatal("the stack pointer is outside the stack range of the running context (the code runs on a stack that makecontext did not make)\n");
    struct __nyancc_mcontext *m = &u->uc_mcontext;
    m->__magic = NYANCC_CONTEXT_MAGIC ^ (unsigned long)u;
    m->__thread = thread_id();
    m->__state = CTX_SAVED;
    m->__frame = sp;
    m->__stack_id = cur.id;
    m->__stack_lo = cur.lo;
    m->__stack_hi = cur.top;
    m->__chain_head = cur.head;
    m->__chain_hi = cur.hi;
    m->__chain_state = cur.state;
    save_mask(u);
    return key;
}

/* Resume a context: validate it, install its chain and stack range, restore
   its signal mask and resume the record.  Never returns.  cfa is the frame
   address of the function that resumes (a frame saved below it has returned). */
[[noreturn]] static void context_switch(const ucontext_t *u, unsigned long cfa) {
    check_header(u);
    struct __nyancc_mcontext *m = (struct __nyancc_mcontext *)&u->uc_mcontext;
    unsigned long state = m->__state;
    if (state == CTX_FINISHED)
        fatal("the context has finished (its function returned; a finished context cannot be resumed)\n");
    if (state == CTX_RUNNING)
        fatal("the context is running or was left without being saved (only a context saved by getcontext or swapcontext can be resumed again)\n");
    if (state != CTX_MADE && state != CTX_SAVED)
        fatal("the context has an invalid state (corrupted)\n");
    struct __nyancc_ctx_state cur;
    __nyancc_ctx_get(&cur);
    if (m->__stack_lo != 0 && (m->__frame < m->__stack_lo || m->__frame > m->__stack_hi))
        fatal("the stack range of the context does not contain its saved stack pointer\n");
    long value = 1;
    if (state == CTX_MADE) {
        if (m->__stack_id == cur.id)
            fatal("the context's own stack is the stack that is running\n");
        value = (long)u; /* the argument of the entry function */
    } else if (m->__stack_id == cur.id) {
        /* A jump within one stack, as longjmp: the frame must be live and no
           clean-up scope may be skipped. */
        if (m->__frame < cfa)
            fatal("the function that called getcontext or swapcontext has already returned\n");
        __nyancc_chain_check(m->__chain_head, m->__chain_state);
    }
    if (m->__stack_id != cur.id || state == CTX_MADE) {
        struct __nyancc_ctx_state next;
        next.head = m->__chain_head;
        next.hi = m->__chain_hi;
        next.state = m->__chain_state;
        next.id = m->__stack_id;
        next.lo = m->__stack_lo;
        next.top = m->__stack_hi;
        __nyancc_ctx_set(&next);
    }
    if (state == CTX_MADE)
        m->__state = CTX_RUNNING;
    restore_mask(u);
    __nyancc_resume(m->__record, value, context_key());
}

[[noreturn]] void __nyancc_context_switch(const ucontext_t *u) {
    context_switch(u, __nyancc_frame_address());
}

[[noreturn]] static void terminate(void) {
#ifdef NYANCC_FREESTANDING
    for (;;)
        sys(NYANCC_SYS_EXIT_GROUP, 0, 0, 0, 0);
#else
    exit(0); /* as glibc: a context with no uc_link ends the process through exit(0) */
#endif
}

/* The entry of every context made by makecontext, on the new stack, with the
   ucontext_t as its argument.  The first thing on the stack is the context's
   boundary record: a raise that nothing in the coroutine catches reaches it
   and stops the program. */
[[noreturn]] static void __nyancc_context_entry(void *arg) {
    ucontext_t *u = arg;
    void (*fn)(void) = u->uc_mcontext.__fn;
    unsigned long argc = u->uc_mcontext.__argc;
    long long a[6];
    for (int i = 0; i < 6; i++)
        a[i] = u->uc_mcontext.__args[i];
    _Alignas(8) unsigned char record[128]; /* struct __nyancc_rec */
    __nyancc_ctx_boundary(record, "makecontext");
    switch (argc) {
    case 0: fn(); break;
    case 1: ((void (*)(int))fn)((int)a[0]); break;
    case 2: ((void (*)(int, int))fn)((int)a[0], (int)a[1]); break;
    case 3: ((void (*)(int, int, int))fn)((int)a[0], (int)a[1], (int)a[2]); break;
    case 4: ((void (*)(int, int, int, int))fn)((int)a[0], (int)a[1], (int)a[2], (int)a[3]); break;
    case 5: ((void (*)(int, int, int, int, int))fn)((int)a[0], (int)a[1], (int)a[2], (int)a[3], (int)a[4]); break;
    default: ((void (*)(int, int, int, int, int, int))fn)((int)a[0], (int)a[1], (int)a[2], (int)a[3], (int)a[4], (int)a[5]); break;
    }
    u->uc_mcontext.__state = CTX_FINISHED;
    ucontext_t *next = u->uc_link;
    if (next)
        __nyancc_context_switch(next);
    terminate();
}

void makecontext(ucontext_t *u, void (*fn)(void), int argc, ...) {
    unsigned long key = context_key();
    if (!u)
        fatal("makecontext: null context pointer\n");
    if (argc < 0 || argc > 6)
        fatal("makecontext: more than 6 int arguments\n");
    if (!fn)
        fatal("makecontext: null function\n");
    unsigned long lo = (unsigned long)u->uc_stack.ss_sp;
    unsigned long size = (unsigned long)u->uc_stack.ss_size;
    if (lo == 0)
        fatal("makecontext: uc_stack.ss_sp is null (set uc_stack.ss_sp and ss_size after getcontext)\n");
    if (size < NYANCC_UCONTEXT_STACK_MIN)
        fatal("makecontext: uc_stack.ss_size is too small (a context needs at least 8192 bytes: the boundary record, the entry and the platform's signal frame)\n");
    if (lo + size < lo)
        fatal("makecontext: uc_stack wraps around the address space\n");
    struct __nyancc_mcontext *m = &u->uc_mcontext;
    if (m->__magic != (NYANCC_CONTEXT_MAGIC ^ (unsigned long)u)) {
        /* Not initialised by nyancc's getcontext (zeroed, or from the C
           library): take the stack and link, and unblock every signal. */
#ifdef __ILP32__
        for (int i = 0; i < 32; i++)
#else
        for (int i = 0; i < 16; i++)
#endif
            u->uc_sigmask.__val[i] = 0;
    }
    unsigned long top = (lo + size) & ~15UL;
    va_list ap;
    va_start(ap, argc);
    for (int i = 0; i < 6; i++)
        m->__args[i] = i < argc ? (long long)va_arg(ap, int) : 0;
    va_end(ap);
    m->__magic = NYANCC_CONTEXT_MAGIC ^ (unsigned long)u;
    m->__thread = thread_id();
    m->__state = CTX_MADE;
    m->__frame = top - 1;
    m->__stack_id = lo;
    m->__stack_lo = lo;
    m->__stack_hi = lo + size;
    m->__chain_head = 0;
    m->__chain_hi = 0;
    m->__chain_state = 0;
    m->__fn = fn;
    m->__argc = (unsigned long)argc;
    __nyancc_checkpoint_start(m->__record, (void *)top, __nyancc_context_entry, key);
}

int setcontext(const ucontext_t *u) {
    context_switch(u, __nyancc_frame_address());
}
