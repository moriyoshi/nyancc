/* Library half of nyancc's setjmp family.  setjmp, _setjmp and sigsetjmp are
   compiler built-ins (nyanjit checkpoints in the caller's frame); this file
   holds what they call and the jumping functions, which check a jmp_buf
   before resuming it.  Every failed check writes one line to standard error
   with raw system calls and raises SIGABRT.

   The resume key is a process-wide secret made at the first checkpoint, from
   getrandom, and kept in a private variable.  Both the checkpoint (through
   __nyancc_setjmp_enter) and the resume (here) get it through functions of this
   file, so separately built objects that each embed this file agree on one
   copy: the linker coalesces the weak definitions and with them the variable.
   A second key, for ucontext objects, follows the same pattern. */
#include <setjmp.h>
#include <stdatomic.h>

long __nyancc_syscall(long, long, long, long, long, long);
/* The words of the chain state in a jmp_buf: pointers of the target. */
#ifdef __ILP32__
typedef unsigned int jword;
#else
typedef unsigned long long jword;
#endif
/* The unwind chain (library/unwind.c): the head and its scope state are saved
   at setjmp, and longjmp stops the program if it would skip clean-up scopes,
   or, built with NYANCC_UNWIND_LONGJMP (-funwind-longjmp), runs them first. */
void __nyancc_chain_snapshot(jword *head, jword *state);
void __nyancc_chain_check(jword head, jword state);
#ifdef NYANCC_UNWIND_LONGJMP
/* -funwind-longjmp: runs the clean-ups of the skipped scopes (library/unwind.c)
   and calls finish; returns only if nothing has to run. */
void __nyancc_longjmp_unwind(jword head, jword state, void *env, int value, unsigned long flags, void (*finish)(void *, int, unsigned long));
#endif
unsigned long __nyancc_ctx_stack_id(void);
/* The async-signal-safety guard (library/signal_state.c): the hooks are set
   once the program installs a handler through nyancc. */
unsigned long __nyancc_asu_depth(void);
void __nyancc_asu_depth_restore(unsigned long);
[[noreturn]] void __nyancc_unwind_fatal(const char *, const char *);
[[noreturn]] void __nyancc_resume(void *, long, unsigned long);
/* The calling function's canonical frame address: the stack pointer its caller
   had at the call (a built-in of the compiler). */
unsigned long __nyancc_frame_address(void);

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
/* The word is 32 bits: the magic is a sanity check of the buffer's contents,
   the secret that protects the resume is the key. */
#define NYANCC_JMPBUF_MAGIC 0x6a6d7062UL
#else
#define NYANCC_JMPBUF_MAGIC 0x6a616f6a6d70627aUL
#endif
#define NYANCC_SIGABRT 6
#define NYANCC_EINTR 4

static unsigned long sys(long number, long a, long b, long c, long d) {
    return __nyancc_syscall(number, a, b, c, d, 0);
}

[[noreturn]] static void fatal(const char *message) {
    unsigned long length = 0;
    while (message[length])
        length++;
    sys(NYANCC_SYS_WRITE, 2, (long)message, (long)length, 0);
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

static atomic_ulong setjmp_key;

/* Lazy initialisation with an atomic once: racing threads each draw a value
   and the first compare-and-swap wins.  The key is never zero.  There is no
   fallback to a weak value: if the kernel cannot supply random bytes the
   program stops. */
static unsigned long make_key(atomic_ulong *slot) {
    unsigned long key = 0;
    for (;;) {
        long got = (long)sys(NYANCC_SYS_GETRANDOM, (long)&key, sizeof key, 0, 0);
        if (got == (long)sizeof key && key != 0)
            break;
        if (got < 0 && got != -NYANCC_EINTR)
            fatal("nyancc: setjmp: getrandom failed, cannot make the resume key\n");
        key = 0;
    }
    unsigned long expected = 0;
    if (atomic_compare_exchange_strong(slot, &expected, key))
        return key;
    return expected;
}

static unsigned long resume_key(void) {
    unsigned long key = atomic_load_explicit(&setjmp_key, memory_order_acquire);
    return key ? key : make_key(&setjmp_key);
}

#ifdef NYANCC_I386_FREESTANDING
/* One thread of control and no thread-local storage in a freestanding 386 image. */
static unsigned char thread_token;
#else
static _Thread_local unsigned char thread_token;
#endif

static unsigned long thread_id(void) {
    return (unsigned long)&thread_token;
}

unsigned long __nyancc_setjmp_enter(struct __nyancc_jmp_buf *env, void *frame, int savemask) {
    unsigned long key = resume_key();
    env->__magic = NYANCC_JMPBUF_MAGIC ^ (unsigned long)env;
    env->__thread = thread_id();
    env->__frame = (unsigned long)frame;
    env->__mask_was_saved = 0;
    env->__saved_mask = 0;
    env->__handler_depth = __nyancc_asu_depth();
    __nyancc_chain_snapshot(&env->__chain_head, &env->__chain_state);
    env->__stack_id = __nyancc_ctx_stack_id();
    if (savemask & 2)
        env->__mask_was_saved = 2; /* made by sigsetjmp, mask not saved */
    if (savemask & 1) {
#ifdef __ILP32__
        unsigned long long mask = 0;
#else
        unsigned long mask = 0;
#endif
        if ((long)sys(NYANCC_SYS_RT_SIGPROCMASK, 0, 0, (long)&mask, 8) != 0) /* query only */
            fatal("nyancc: sigsetjmp: cannot read the signal mask\n");
        /* glibc keeps signals 32 and 33 for itself; leave them out. */
#ifdef __ILP32__
        env->__saved_mask = mask & ~((1ULL << 31) | (1ULL << 32));
#else
        env->__saved_mask = mask & ~((1UL << 31) | (1UL << 32));
#endif
        env->__mask_was_saved = 1;
    }
    return key;
}

/* A jump that leaves a signal handler must be a siglongjmp to a buffer made
   by sigsetjmp (docs/DESIGN-unwind.md 2.4). */
static void check_handler_jump(struct __nyancc_jmp_buf *env, unsigned long sigjump) {
    if (__nyancc_asu_depth() > env->__handler_depth && (!sigjump || !env->__mask_was_saved))
        __nyancc_unwind_fatal("async-signal-safety", "longjmp out of a signal handler: use siglongjmp with a buffer made by sigsetjmp");
}

/* The last step of a jump, once the chain is as it was at the setjmp. */
[[noreturn]] static void resume_buffer(void *p, int value, unsigned long flags) {
    struct __nyancc_jmp_buf *env = p;
    unsigned long sigjump = flags >> 1 & 1; /* bit 0 (the jump leaves a handler) is the unwind's */
    unsigned long depth = __nyancc_asu_depth();
    if (depth > env->__handler_depth) {
        /* The jump leaves a signal handler.  Only siglongjmp to a buffer made
           by sigsetjmp may; anything else would skip the entry thunk's exit
           and leave the thread believing it is still in a handler. */
        check_handler_jump(env, sigjump);
        __nyancc_asu_depth_restore(env->__handler_depth);
    }
    if (env->__mask_was_saved == 1) {
#ifdef __ILP32__
        unsigned long long mask = env->__saved_mask;
#else
        unsigned long mask = env->__saved_mask;
#endif
        if ((long)sys(NYANCC_SYS_RT_SIGPROCMASK, 2, (long)&mask, 0, 8) != 0) /* SIG_SETMASK */
            fatal("nyancc: siglongjmp: cannot restore the signal mask\n");
    }
    __nyancc_resume(env, value ? value : 1, resume_key());
}

[[noreturn]] static void jump(struct __nyancc_jmp_buf *env, int value, int sigjump, unsigned long cfa) {
    if (env->__magic != (NYANCC_JMPBUF_MAGIC ^ (unsigned long)env))
        fatal("nyancc: longjmp: jmp_buf not created by nyancc's setjmp\n");
    if (env->__thread != thread_id())
        fatal("nyancc: longjmp: jmp_buf was filled in by another thread or program\n");
    if (env->__stack_id != __nyancc_ctx_stack_id())
        fatal("nyancc: longjmp: the jmp_buf was saved in another context (a jump across makecontext/swapcontext stacks)\n");
    /* The marker lies in the frame of the function that called setjmp, at or
       above the stack pointer that function had when it called longjmp (cfa);
       a marker below it belongs to a frame that has returned.  The comparison
       uses the frame address, not a local of this library, so it does not
       depend on how big the library's frames are. */
    if (env->__frame < cfa)
        fatal("nyancc: longjmp: the function that called setjmp has already returned\n");
#ifdef NYANCC_UNWIND_LONGJMP
    /* The clean-ups of the scopes the jump skips run first (innermost first),
       so a jump that cannot be taken is refused before any of them. */
    check_handler_jump(env, (unsigned long)sigjump);
    unsigned long flags = (__nyancc_asu_depth() > env->__handler_depth ? 1UL : 0UL) | (sigjump ? 2UL : 0UL);
    __nyancc_longjmp_unwind(env->__chain_head, env->__chain_state, env, value, flags, resume_buffer);
    /* Returned: nothing had to run. */
    resume_buffer(env, value, flags);
#else
    __nyancc_chain_check(env->__chain_head, env->__chain_state);
    resume_buffer(env, value, sigjump ? 2UL : 0UL);
#endif
}

[[noreturn]] void longjmp(jmp_buf env, int value) { jump(env, value, 0, __nyancc_frame_address()); }
[[noreturn]] void _longjmp(jmp_buf env, int value) { jump(env, value, 0, __nyancc_frame_address()); }
[[noreturn]] void siglongjmp(sigjmp_buf env, int value) { jump(env, value, 1, __nyancc_frame_address()); }

#ifdef NYANCC_INTERPOSE
/* Interposition of libc's jumping functions (docs/DESIGN-unwind.md 2.3).  A
   hosted object that uses the unwind chain or setjmp also defines, as weak
   symbols of default visibility (the object writer adds the aliases for the
   __nyancc_x_ names below), libc's longjmp, _longjmp, siglongjmp and the
   fortified __longjmp_chk.  In an executable they preempt libc's for the
   executable and for the shared libraries that reach them through the PLT.
   They are separate functions from the longjmp above, which nyancc code calls
   directly: those never forward to libc and cannot recurse into these.

   A buffer with nyancc's magic is resumed by jump(), under every rule above.  A
   buffer without it was made by libc's setjmp.  It is handed to libc's
   function (found with dlsym(RTLD_NEXT)) only when the jump discards no
   record of the unwind chain; the target stack pointer is read from the
   buffer (glibc keeps it XORed with a per-process guard, which is the second
   word of AT_RANDOM; on x86-64 it is also rotated).  Anything that cannot be
   shown safe stops the program. */
/* dlsym and getauxval are libc's, referred to with weak undefined symbols
   (the object writer maps the __nyancc_weak_ prefix): an object that uses the
   unwind chain links with no libc at all, and only a jump with a buffer made
   by libc needs them. */
void *__nyancc_weak_dlsym(void *, const char *);
unsigned long __nyancc_weak_getauxval(unsigned long);
void *__nyancc_unwind_head(void);
void __nyancc_native_jump_check(unsigned long target, const char *name);

#define NYANCC_RTLD_NEXT ((void *)-1)
#define NYANCC_AT_RANDOM 25UL

static unsigned long guard_word(void) {
    unsigned long (*volatile get)(unsigned long) = __nyancc_weak_getauxval;
    const unsigned char *random = get ? (const unsigned char *)get(NYANCC_AT_RANDOM) : 0;
    unsigned long guard = 0;
    if (!random)
        fatal("nyancc: longjmp: a jmp_buf not made by nyancc's setjmp cannot be checked: libc's getauxval is not linked or the process has no AT_RANDOM bytes\n");
#ifdef __ILP32__
    for (int i = 7; i >= 4; i--) /* the second word of AT_RANDOM */
#else
    for (int i = 15; i >= 8; i--)
#endif
        guard = guard << 8 | random[i];
    return guard;
}

/* The stack pointer a libc jmp_buf restores. */
static unsigned long native_target(const unsigned long *buf) {
    unsigned long guard = guard_word();
#if defined(__ILP32__)
    unsigned long mangled = buf[4]; /* JB_SP of glibc's i386 jmp_buf; mangled: xor with the guard, then rotate left by 9 */
    return (mangled >> 9 | mangled << 23) ^ guard;
#elif defined(__NYANCC_LONG_DOUBLE_BINARY128__)
    return buf[13] ^ guard; /* JB_SP of glibc's aarch64 jmp_buf */
#else
    unsigned long mangled = buf[6]; /* JB_RSP; mangled: xor with the guard, then rotate left by 17 */
    return (mangled >> 17 | mangled << 47) ^ guard;
#endif
}

static atomic_ulong real_function[4];

[[noreturn]] static void native_jump(struct __nyancc_jmp_buf *env, int value, int which, const char *name, void *self, unsigned long cfa) {
    /* A handler nyancc entered keeps a depth that only its thunk lowers, and a
       buffer made by libc does not say whether the jump leaves the handler. */
    if (__nyancc_asu_depth() > 0)
        __nyancc_unwind_fatal("async-signal-safety", "a native longjmp or siglongjmp with a buffer not made by nyancc's setjmp, called in a signal handler that nyancc entered: nyancc cannot tell whether it leaves the handler");
    /* Nothing to protect unless some record is live: the common case of a
       native library that does its own setjmp and longjmp costs one load. */
    if (__nyancc_unwind_head()) {
        unsigned long target = native_target((const unsigned long *)env);
        unsigned long distance = target - cfa;
        /* The target is the stack pointer of a frame that is still live: at
           or above the caller's (a little below is a frame that moved its
           stack pointer between setjmp and longjmp), and not absurdly far. */
#ifdef __ILP32__
        if (distance >= (1UL << 30) && distance < -65536UL)
#else
        if (distance >= (1UL << 36) && distance < -65536UL)
#endif
            fatal("nyancc: longjmp: a jmp_buf not made by nyancc's setjmp does not restore a live stack pointer of this thread (the buffer is stale, from another thread, or not a glibc buffer)\n");
        __nyancc_native_jump_check(target, name);
    }
    unsigned long real = atomic_load_explicit(&real_function[which], memory_order_acquire);
    if (!real) {
        void *(*volatile lookup)(void *, const char *) = __nyancc_weak_dlsym;
        void *found = lookup ? lookup(NYANCC_RTLD_NEXT, name) : 0;
        if (!found || found == self)
            fatal("nyancc: longjmp: a jmp_buf not made by nyancc's setjmp reached the interposed libc function, but libc's own cannot be found with dlsym(RTLD_NEXT) (a statically linked program, or one with no libc, has none to forward to)\n");
        real = (unsigned long)found;
        atomic_store_explicit(&real_function[which], real, memory_order_release);
    }
    ((void (*)(void *, int))real)(env, value);
    fatal("nyancc: longjmp: libc's longjmp returned\n");
}

[[noreturn]] static void interposed(struct __nyancc_jmp_buf *env, int value, int sigjump, int which, const char *name, void *self, unsigned long cfa) {
    if (env->__magic == (NYANCC_JMPBUF_MAGIC ^ (unsigned long)env)) {
        /* glibc turns the fortified siglongjmp into __longjmp_chk too: a
           buffer made by sigsetjmp is then jumped to as by siglongjmp. */
        if (sigjump < 0)
            sigjump = env->__mask_was_saved != 0;
        jump(env, value, sigjump, cfa);
    }
    native_jump(env, value, which, name, self, cfa);
}

[[noreturn]] void __nyancc_x_longjmp(jmp_buf env, int value) { interposed(env, value, 0, 0, "longjmp", (void *)__nyancc_x_longjmp, __nyancc_frame_address()); }
[[noreturn]] void __nyancc_x__longjmp(jmp_buf env, int value) { interposed(env, value, 0, 1, "_longjmp", (void *)__nyancc_x__longjmp, __nyancc_frame_address()); }
[[noreturn]] void __nyancc_x_siglongjmp(sigjmp_buf env, int value) { interposed(env, value, 1, 2, "siglongjmp", (void *)__nyancc_x_siglongjmp, __nyancc_frame_address()); }
[[noreturn]] void __nyancc_x___longjmp_chk(jmp_buf env, int value) { interposed(env, value, -1, 3, "__longjmp_chk", (void *)__nyancc_x___longjmp_chk, __nyancc_frame_address()); }
#endif
