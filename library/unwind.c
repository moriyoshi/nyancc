/* Runtime of nyancc's unwind chain (docs/DESIGN-unwind.md, "Chain design").

   Every function that has clean-up scopes, defer statements, VLAs or a try
   statement registers one record in its own frame and links it into a
   per-thread chain.  The compiler emits the calls to this file and the
   per-function landing pad: the record carries a checkpoint taken in the
   function, the pad runs the clean-ups of the scopes that are active (the
   record's "state"), then calls __nyancc_unwind_next to go on.  A try statement
   adds a second checkpoint, in a frame object, which phase two of a raise
   resumes once the clean-ups inside the try have run.

   Every failed check stops the program: one line on standard error, written
   with raw system calls, then SIGABRT.  Nothing here continues after a
   detected inconsistency.

   Two process-wide secrets, made lazily from getrandom, are never zero: the
   resume key given to nyanjit's checkpoint and resume (separate from
   setjmp's), and the canary secret.  A record carries self = its own address
   and check = secret ^ self ^ headp ^ kind ^ name. */
#include <stdatomic.h>
#include <stdunwind.h>

long __nyancc_syscall(long, long, long, long, long, long);
/* Records and try frames are word aligned. */
#ifdef __ILP32__
#define WORD_ALIGN_MASK 3
#else
#define WORD_ALIGN_MASK 7
#endif
/* A pointer-sized word of the chain state kept in a jmp_buf or a context. */
#ifdef __ILP32__
typedef unsigned int jword;
#else
typedef unsigned long long jword;
#endif
[[noreturn]] void __nyancc_resume(void *, long, unsigned long);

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

#define NYANCC_SIGABRT 6
#define NYANCC_EINTR 4

#define SCOPE 1UL
#define BOUNDARY 2UL
#define PLAIN 4UL /* a boundary record whose function has no scopes of its own */
#define PADLESS 8UL /* the function has no scope action at all: its record has no landing pad (no checkpoint) */
#define HANDLER 16UL /* a boundary record made by the entry of a signal handler (see __nyancc_unwind_handler_mark) */
#define KINDMASK 3UL /* SCOPE or BOUNDARY; PLAIN, PADLESS and the caller kind are separate fields of kind */
/* Who called a function that may be entered from outside the chain, stored
   above the flags of a boundary record (kind >> CALLER_SHIFT) for the message
   a raise that reaches the boundary prints. */
#define CALLER_SHIFT 8
#define CALLER_NYANCC 0UL     /* code of a nyancc function that takes part in the chain */
#define CALLER_NATIVE 1UL  /* an address outside every range this build knows */
#define CALLER_GATEWAY 2UL /* nyancc-generated code that is not part of the chain: an entry or adapter, library code */
#define CALLER_UNKNOWN 3UL /* no return address, or no usable code-range information */
#define CALLER_CONTEXT 4UL /* the bottom of a makecontext stack (library/context.c) */
#define MAXSLOT 8
#define SPAN (1UL << 30)
/* How far above the highest record a try frame may lie. A 32-bit stack can
   end within SPAN / 16 of the top of the address space: the sum saturates. */
#ifdef __ILP32__
#define hi_limit(t) ((t)->hi + SPAN / 16 < (t)->hi ? ~0UL : (t)->hi + SPAN / 16)
#else
#define hi_limit(t) ((t)->hi + SPAN / 16)
#endif
#define WILD (~0UL)

typedef struct __nyancc_rec rec_t;
typedef struct __nyancc_try try_t;

static unsigned long sys(long number, long a, long b, long c, long d) {
    return __nyancc_syscall(number, a, b, c, d, 0);
}

/* Message assembly without libc: up to eight pieces in a fixed buffer. */
struct message {
    char text[600];
    unsigned long length;
};

static void add(struct message *m, const char *s) {
    while (*s && m->length < sizeof m->text - 2)
        m->text[m->length++] = *s++;
}

static void add_number(struct message *m, unsigned long v) {
    char digits[24];
    int n = 0;
    do {
        digits[n++] = (char)('0' + v % 10);
        v /= 10;
    } while (v);
    while (n)
        if (m->length < sizeof m->text - 2)
            m->text[m->length++] = digits[--n];
}

static void add_hex(struct message *m, unsigned long v) {
    add(m, "0x");
    int started = 0;
    for (int shift = 60; shift >= 0; shift -= 4) {
        int d = (int)((v >> shift) & 15);
        if (d || started || shift == 0) {
            started = 1;
            if (m->length < sizeof m->text - 2)
                m->text[m->length++] = (char)(d < 10 ? '0' + d : 'a' + d - 10);
        }
    }
}

[[noreturn]] static void stop(struct message *m) {
    m->text[m->length++] = '\n';
    sys(NYANCC_SYS_WRITE, 2, (long)m->text, (long)m->length, 0);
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

[[noreturn]] static void fatal(const char *a) {
    struct message m = {{0}, 0};
    add(&m, "nyancc: unwind: ");
    add(&m, a);
    stop(&m);
}

[[noreturn]] static void fatal2(const char *a, const char *b, const char *c) {
    struct message m = {{0}, 0};
    add(&m, "nyancc: unwind: ");
    add(&m, a);
    add(&m, b ? b : "?");
    add(&m, c);
    stop(&m);
}

static atomic_ulong unwind_key, unwind_secret;

static unsigned long make_random(atomic_ulong *slot) {
    unsigned long value = 0;
    for (;;) {
        long got = (long)sys(NYANCC_SYS_GETRANDOM, (long)&value, sizeof value, 0, 0);
        if (got == (long)sizeof value && value != 0)
            break;
        if (got < 0 && got != -NYANCC_EINTR)
            fatal("getrandom failed, cannot make the unwind key\n");
        value = 0;
    }
    unsigned long expected = 0;
    if (atomic_compare_exchange_strong(slot, &expected, value))
        return value;
    return expected;
}

static unsigned long key_value(void) {
    unsigned long v = atomic_load_explicit(&unwind_key, memory_order_acquire);
    return v ? v : make_random(&unwind_key);
}

static unsigned long secret_value(void) {
    unsigned long v = atomic_load_explicit(&unwind_secret, memory_order_acquire);
    return v ? v : make_random(&unwind_secret);
}

void __nyancc_thread_guard(void (*)(void *), void *);

struct thread {
    rec_t *head;
    unsigned long guarded; /* the thread-exit guard is registered */
    unsigned long hi;   /* highest record address pushed on this thread */
    unsigned long busy; /* payload slots in use */
    unsigned long live; /* thread-exit guard: records ever pushed, see thread_exit */
    unsigned long entry; /* a signal handler is about to be called by the entry thunk (-funwind-longjmp) */
    unsigned long ctx_id, ctx_lo, ctx_hi; /* the context this thread runs: stack identity and range (library/context.c) */
    const void *tag[MAXSLOT];
    const char *tag_name[MAXSLOT];
    unsigned long size[MAXSLOT];
    _Alignas(16) unsigned char slot[MAXSLOT][NYANCC_UNWIND_PAYLOAD_MAX];
};

/* Freestanding programs have no thread-local storage the object file can use
   without undefined symbols, and one thread of control: the chain head is a
   plain object there (the driver selects this source with NYANCC_FREESTANDING). */
#ifdef NYANCC_FREESTANDING
static struct thread th;
#else
static _Thread_local struct thread th;
#endif

static unsigned long record_check(const rec_t *r, unsigned long secret) {
    return secret ^ r->self ^ r->headp ^ r->kind ^ (unsigned long)r->name;
}

static unsigned long try_check(const try_t *f, unsigned long secret) {
    return secret ^ f->self ^ f->rec;
}

/* Why a record is not acceptable as the link above `below` (an address).
   Returns 0 when valid.  The upper bound is the highest record address this
   thread has pushed, so no unmapped memory is read. */
static const char *invalid_record(const struct thread *t, const rec_t *r, unsigned long below, unsigned long secret) {
    unsigned long a = (unsigned long)r;
    if (a & WORD_ALIGN_MASK)
        return "record is not word aligned";
    if (a <= below)
        return "record lies below its inner record or the stack pointer";
    if (a > t->hi)
        return "record lies outside this thread's stack";
    if (a - below > SPAN)
        return "record is more than 1 GiB above its inner record";
    if (r->self != a || r->check != record_check(r, secret))
        return "record canary mismatch";
    if ((r->kind & KINDMASK) != SCOPE && (r->kind & KINDMASK) != BOUNDARY)
        return "record kind is invalid";
    if ((r->kind & KINDMASK) == SCOPE && (r->kind >> CALLER_SHIFT) != 0)
        return "record kind is invalid";
    return 0;
}

[[noreturn]] static void corrupted(const char *why, const rec_t *last_valid) {
    struct message m = {{0}, 0};
    add(&m, "nyancc: unwind: chain corrupted by a non-local jump from native code or by a stray write (");
    add(&m, why);
    add(&m, "); last valid record: ");
    if (last_valid) {
        add(&m, last_valid->name ? last_valid->name : "?");
        add(&m, " at ");
        add_hex(&m, (unsigned long)last_valid);
    } else {
        add(&m, "none");
    }
    stop(&m);
}

/* Called by the thread-key destructor when a thread ends: a record that is
   still linked belongs to a scope the thread left without running it. */
static void __nyancc_thread_exit(void *thread) {
    /* The thread's own block is handed over: thread-local storage of the JIT
       is no longer reachable from a key destructor (glibc clears the thread's
       values before it runs them). */
    struct thread *t = thread;
    if (!t->head)
        return;
    /* By now the exit may have reused the stack of the frames that were left
       (pthread_exit unwinds, then runs the destructors above them), so a
       record is read only if its canary still matches. */
    struct message names = {{0}, 0};
    unsigned long count = 0, valid = 0;
    unsigned long secret = secret_value();
    int overwritten = 0;
    for (rec_t *r = t->head; r && count < 4096; r = (rec_t *)r->prev) {
        if ((unsigned long)r > t->hi || ((unsigned long)r & WORD_ALIGN_MASK) || r->self != (unsigned long)r || r->check != record_check(r, secret)) {
            overwritten = 1;
            break;
        }
        count++;
        if (valid++ < 4) {
            if (valid > 1)
                add(&names, ", ");
            add(&names, "'");
            add(&names, r->name ? r->name : "?");
            add(&names, "'");
        }
    }
    names.text[names.length] = 0;
    struct message m = {{0}, 0};
    add(&m, "nyancc: unwind: thread exited with ");
    if (count == 0) {
        add(&m, "a live scope whose record the exit has already overwritten");
    } else {
        add_number(&m, count);
        add(&m, count == 1 ? " live scope: " : " live scopes: ");
        add(&m, names.text);
        if (overwritten)
            add(&m, ", and more that the exit has overwritten");
    }
    stop(&m);
}

static void fill(rec_t *r, struct thread *t, unsigned long kind, const char *name, unsigned long secret) {
    unsigned long a = (unsigned long)r;
    rec_t *prev = t->head;
    if (prev) {
        const char *why = invalid_record(t, prev, a, secret);
        if (why)
            corrupted(why, 0);
    }
    if (a > t->hi)
        t->hi = a;
    r->prev = (unsigned long)prev;
    r->self = a;
    r->kind = kind;
    r->headp = (unsigned long)&t->head;
    r->name = name;
    r->check = record_check(r, secret);
    r->state = 0;
    r->stop = 0;
    r->uw_rec = 0;
    r->uw_try = 0;
    r->uw_slot = 0;
    r->trys = 0;
    r->padding = 0;
    t->head = r; /* published last: a signal handler sees a complete record */
    if (!t->guarded) {
        t->guarded = 1;
        __nyancc_thread_guard(__nyancc_thread_exit, t);
    }
}

/* flags: 8 no scope action at all (see __nyancc_unwind_enter), 1 a boundary, 2 plain (the function has no clean-up, defer or try of
   its own: VLAs only, or nothing; a longjmp may discard such a record).
   Returns the resume key. */
unsigned long __nyancc_unwind_push(void *rp, const char *name, unsigned long flags) {
    unsigned long key = key_value();
    unsigned long k = ((flags & 1) ? BOUNDARY : SCOPE) | ((flags & 2) ? PLAIN : 0) | ((flags & 8) ? PADLESS : 0);
    fill(rp, &th, k, name, secret_value());
    return key;
}

/* Where a function that may be entered from outside the chain was called
   from, by the return address its prologue read.  Only the code of the
   program's own functions takes part in the chain (library code, entries,
   adapters and everything native do not), and an address that no range
   vouches for is never nyancc: a wrong or missing answer errs on the side of a
   boundary record.  The address a call returns to is one past the call
   instruction, so the byte before it is the one tested.

   Four builds of this file:
   - NYANCC_RANGES_SECTION: hosted object files and executables.  The program's
     function bodies are in the section nyancc_text, whose bounds the linker names
     (__start_nyancc_text, __stop_nyancc_text; for every object of one link, so
     functions in separately generated objects of one executable or shared
     object see each other).
   - NYANCC_RANGES_LOCAL: freestanding objects and executables.  The same section,
     with bounds the object defines itself (__nyancc_chain_lo, __nyancc_chain_hi, local
     symbols), so the object has no undefined symbols and no dependence on how
     a linker script places sections.  Separately generated freestanding
     objects do not see each other's functions: a call between them is a
     boundary.
   - NYANCC_RANGES_TABLE: the JIT.  The host hands over a table of the code
     ranges of this Program's functions (struct below), because the
     executable memory is mapped one function at a time.  A second Program of
     the same process has its own table, its own chain and its own copy of
     this file: its code is not nyancc code to this chain.
   - neither (Go assembly, .syso, Go object entries): nothing is known, every
     entry is a boundary (the conservative rule). */
#if defined(__NYANCC_LONG_DOUBLE_BINARY128__)
#define RETURN_ALIGN_MASK 3UL
#else
#define RETURN_ALIGN_MASK 0UL
#endif

#if defined(NYANCC_RANGES_SECTION) || defined(NYANCC_RANGES_LOCAL)
#if defined(NYANCC_RANGES_LOCAL)
/* Freestanding objects stay self-contained (no undefined symbols, no
   dependence on the linker naming orphan sections): the object defines both
   as local symbols at the ends of its own nyancc_text. */
extern const char __nyancc_chain_lo[], __nyancc_chain_hi[];
#define CHAIN_LO __nyancc_chain_lo
#define CHAIN_HI __nyancc_chain_hi
#else
extern const char __start_nyancc_text[], __stop_nyancc_text[];
#define CHAIN_LO __start_nyancc_text
#define CHAIN_HI __stop_nyancc_text
#endif

static unsigned long classify(unsigned long ra) {
    unsigned long lo = (unsigned long)CHAIN_LO, hi = (unsigned long)CHAIN_HI;
    if (ra == 0 || (ra & RETURN_ALIGN_MASK) || lo >= hi)
        return CALLER_UNKNOWN;
    return ra - 1 >= lo && ra - 1 < hi ? CALLER_NYANCC : CALLER_NATIVE;
}
#elif defined(NYANCC_RANGES_TABLE)
/* word 0: the chain ranges (start, end pairs in ascending order), 1: their
   count, 2: check, 3: the gateway ranges, 4: their count, 5: check, 6, 7: the
   lowest start and the highest end of the chain ranges. */
#ifdef __ILP32__
typedef unsigned long long rword; /* the host publishes 64-bit words */
#else
typedef unsigned long rword;
#endif
extern rword __nyancc_code_ranges[8];
#define RANGES_MAGIC 0x6a616f72616e6765ULL

static unsigned long ranges_state; /* 0 unchecked, 1 usable, 2 not usable */
static rword last_hit;     /* index of the range that answered last: a hint only */

static int ranges_valid(rword ptr, rword count, rword check, rword lo, rword hi) {
    if (count == 0 || count > (1UL << 28) || ptr == 0 || (ptr & (sizeof(rword) - 1)))
        return 0;
    const rword *t = (const rword *)ptr;
    rword prev = 0;
    for (rword i = 0; i < count; i++) {
        if (t[2 * i] >= t[2 * i + 1] || t[2 * i] < prev)
            return 0;
        prev = t[2 * i + 1];
    }
    return t[0] == lo && t[2 * count - 1] == hi && check == (RANGES_MAGIC ^ ptr ^ count ^ lo ^ hi);
}

static int search(rword a, const rword *t, rword n) {
    rword lo = 0, hi = n;
    while (lo < hi) {
        rword mid = lo + (hi - lo) / 2;
        if (t[2 * mid] <= a)
            lo = mid + 1;
        else
            hi = mid;
    }
    if (lo == 0 || a >= t[2 * (lo - 1) + 1])
        return 0;
    last_hit = lo - 1;
    return 1;
}

static unsigned long classify_slow(unsigned long ra) {
    const rword *h = __nyancc_code_ranges;
    rword a = ra - 1;
    if (ra == 0 || (ra & RETURN_ALIGN_MASK))
        return CALLER_UNKNOWN;
    unsigned long state = ranges_state;
    if (state == 0) {
        state = ranges_valid(h[0], h[1], h[2], h[6], h[7]) && (h[4] == 0 || ranges_valid(h[3], h[4], h[5], ((const rword *)h[3])[0], ((const rword *)h[3])[2 * h[4] - 1])) ? 1 : 2;
        ranges_state = state;
    }
    if (state != 1)
        return CALLER_UNKNOWN;
    const rword *t = (const rword *)h[0];
    if (a >= h[6] && a < h[7] && search(a, t, h[1]))
        return CALLER_NYANCC;
    if (h[4] != 0) {
        const rword *g = (const rword *)h[3];
        rword lo = 0, hi = h[4];
        while (lo < hi) {
            rword mid = lo + (hi - lo) / 2;
            if (g[2 * mid] <= a)
                lo = mid + 1;
            else
                hi = mid;
        }
        if (lo != 0 && a < g[2 * (lo - 1) + 1])
            return CALLER_GATEWAY;
    }
    return CALLER_NATIVE;
}

/* The common answer first: the range that answered last (an index into the
   table, which no one changes once it is validated).  A hit there needs a
   validated table and four loads; every other address, and every address
   when the table was found unusable, goes through the full search. */
static unsigned long classify(unsigned long ra) {
    if (ranges_state == 1 && !(ra & RETURN_ALIGN_MASK)) {
        const rword *t = (const rword *)__nyancc_code_ranges[0];
        rword i = last_hit;
        if (t[2 * i] < ra && ra <= t[2 * i + 1])
            return CALLER_NYANCC;
    }
    return classify_slow(ra);
}
#else
static unsigned long classify(unsigned long ra) {
    (void)ra;
    return CALLER_UNKNOWN;
}
#endif

/* The prologue of a function that may be entered from outside the chain
   (its address is taken, or it is an entry of an object or an extern "Go"
   function).  ra is the return address.  A nyancc caller needs no boundary
   record: the function registers like any other (flags bit 0 cleared), and a
   function with no scope action at all (flags bit 3: no pad, nothing to pop)
   registers nothing, which it
   learns from the answer 0 (and self == 0 in its record: its pop is
   skipped).  Anything else, including an address that nothing vouches for,
   pushes a boundary record that remembers the caller's kind. */
unsigned long __nyancc_unwind_enter(void *rp, const char *name, unsigned long flags, unsigned long ra) {
    unsigned long caller = classify(ra);
    if (caller == CALLER_NYANCC) {
        if (flags & 8) {
            ((rec_t *)rp)->self = 0;
            return 0;
        }
        caller = 0;
        flags &= ~1UL;
    }
    unsigned long key = key_value();
    unsigned long k = ((flags & 1) ? BOUNDARY : SCOPE) | ((flags & 2) ? PLAIN : 0) | ((flags & 8) ? PADLESS : 0) | caller << CALLER_SHIFT;
    if (th.entry) {
        /* The first function the signal thunk enters after it marked the call is
           the handler (it is entered from library code, never from nyancc code). */
        th.entry = 0;
        k |= HANDLER;
    }
    fill(rp, &th, k, name, secret_value());
    return key;
}

/* library/signal.c (built for -funwind-longjmp): the entry thunk marks that it
   is about to call the program's handler, so the record the handler pushes is
   known as a handler's, which a siglongjmp may leave with its scopes run. */
void __nyancc_unwind_handler_mark(unsigned long on) {
    th.entry = on;
}

/* A test hook: the kind of caller a return address stands for
   (CALLER_NYANCC 0, CALLER_NATIVE 1, CALLER_GATEWAY 2, CALLER_UNKNOWN 3). */
unsigned long __nyancc_unwind_caller_kind(unsigned long ra) {
    return classify(ra);
}

void __nyancc_unwind_pop(void *rp) {
    rec_t *r = rp;
    unsigned long secret = secret_value();
    if (r->self != (unsigned long)r || r->check != record_check(r, secret))
        fatal("scope exit: the function's own record is corrupted\n");
    rec_t **hp = (rec_t **)r->headp;
    rec_t *head = *hp;
    if (head != r) {
        struct thread *t = (struct thread *)hp;
        struct message m = {{0}, 0};
        add(&m, "nyancc: unwind: scope exit with live inner records (a native longjmp, swapcontext or a missed pop skipped them); the function '");
        add(&m, r->name ? r->name : "?");
        add(&m, "' is leaving, but the chain head is ");
        const char *why = head ? invalid_record(t, head, (unsigned long)&m, secret) : "empty";
        if (why) {
            add(&m, "not a valid record (");
            add(&m, why);
            add(&m, ")");
        } else {
            add(&m, "the record of '");
            add(&m, head->name ? head->name : "?");
            add(&m, "' (the first skipped clean-up scope)");
        }
        stop(&m);
    }
    *hp = (rec_t *)r->prev;
}

void *__nyancc_unwind_head(void) {
    return th.head;
}

/* Frame objects of a try statement. */
unsigned long __nyancc_try_link(void *fp, void *rp) {
    try_t *f = fp;
    rec_t *r = rp;
    unsigned long secret = secret_value();
    f->rec = (unsigned long)r;
    f->self = (unsigned long)f;
    f->check = try_check(f, secret);
    f->stop = r->state;
    f->prev = r->trys;
    f->mode = NYANCC_TRY_ACTIVE;
    r->trys = (unsigned long)f;
    return key_value();
}

void __nyancc_try_leave(void *fp) {
    try_t *f = fp;
    if (f->mode == NYANCC_TRY_IDLE)
        return;
    unsigned long secret = secret_value();
    rec_t *r = (rec_t *)f->rec;
    if (f->self != (unsigned long)f || f->check != try_check(f, secret) || r->self != (unsigned long)r || r->check != record_check(r, secret))
        fatal("try frame or its function record is corrupted at scope exit\n");
    struct thread *t = (struct thread *)r->headp;
    if (f->mode == NYANCC_TRY_HANDLING && f->slot >= 0 && f->slot < MAXSLOT)
        t->busy &= ~(1UL << f->slot);
    if (r->trys != (unsigned long)f)
        fatal("a try statement was left out of order (its function has an inner live try)\n");
    r->trys = f->prev;
    f->mode = NYANCC_TRY_IDLE;
}

[[noreturn]] void __nyancc_try_nomatch(void *fp) {
    (void)fp;
    fatal("handler entered but no catch clause matched (the try frame was corrupted)\n");
}

[[noreturn]] long __nyancc_try_bad_catch(void) {
    fatal("catch with one argument must be catch (...); a tag needs a declaration (use unwind_none for a tag without payload)\n");
}

[[noreturn]] long __nyancc_try_too_many(void) {
    fatal("a try statement has more than 8 catch clauses\n");
}

/* The unwind itself.  Resume the pad of record r, with the target recorded in
   the record so that nothing about an unwind is kept in a global: an unwind
   can be suspended by a clean-up that raises and catches inside itself. */
[[noreturn]] static void enter_pad(struct thread *t, rec_t *r, rec_t *target, try_t *f, long slot) {
    r->uw_rec = (unsigned long)target;
    r->uw_try = (unsigned long)f;
    r->uw_slot = slot;
    r->stop = (r == target) ? f->stop : 0;
    r->padding = 1;
    t->head = r;
    __nyancc_resume(r->resume, 1, key_value());
}

[[noreturn]] static void longjmp_next(struct thread *, rec_t *, unsigned long);

[[noreturn]] void __nyancc_unwind_next(void *rp) {
    rec_t *r = rp;
    unsigned long secret = secret_value();
    if (r->self != (unsigned long)r || r->check != record_check(r, secret) || !r->padding)
        fatal("the landing pad ended in a record that is not being unwound\n");
    struct thread *t = (struct thread *)r->headp;
    if (t != &th)
        fatal("an unwind was resumed on a different thread than it started on\n");
    if (r->uw_try == 0)
        longjmp_next(t, r, secret); /* an unwind for a longjmp (-funwind-longjmp) */
    if (r->state != r->stop)
        fatal2("the landing pad of '", r->name, "' ended with a scope state that is not the target's\n");
    rec_t *target = (rec_t *)r->uw_rec;
    if (r == target) {
        try_t *f = (try_t *)r->uw_try;
        if (f->self != (unsigned long)f || f->check != try_check(f, secret) || f->rec != (unsigned long)r || f->mode != NYANCC_TRY_ACTIVE)
            fatal("the target try frame is corrupted\n");
        long slot = r->uw_slot;
        r->padding = 0;
        f->mode = NYANCC_TRY_HANDLING;
        f->slot = slot;
        f->cursor = 0;
        f->handled = 0;
        f->once = 0;
        f->payload = (unsigned long)t->slot[slot];
        t->head = r;
        __nyancc_resume(f->resume, 1, key_value());
    }
    /* Pass through: this record is done, go on with the next one. */
    long slot = r->uw_slot;
    try_t *f = (try_t *)r->uw_try;
    rec_t *prev = (rec_t *)r->prev;
    if (!prev)
        fatal("the unwind ran out of records before reaching its target\n");
    const char *why = invalid_record(t, prev, (unsigned long)r, secret);
    if (why)
        corrupted(why, r);
    if ((prev->kind & BOUNDARY) && prev != target)
        fatal("the unwind reached a boundary record after phase one\n");
    t->head = prev;
    r->padding = 0;
    enter_pad(t, prev, target, f, slot);
}

static void copy(void *to, const void *from, unsigned long n) {
    unsigned char *d = to;
    const unsigned char *s = from;
    while (n--)
        *d++ = *s++;
}

/* What a boundary record says about its caller, for the messages of a raise
   and of a longjmp that reach it. */
static void add_caller(struct message *m, unsigned long caller) {
    add(m, caller == CALLER_CONTEXT ? "' marks " : "' was entered from ");
    if (caller == CALLER_NATIVE)
        add(m, "native code (its return address is outside the code of the nyancc functions of the chain)");
    else if (caller == CALLER_GATEWAY)
        add(m, "a gateway (nyancc-generated adapter, entry or library code)");
    else if (caller == CALLER_UNKNOWN)
        add(m, "an unknown caller (no return address, or this build has no code-range information)");
    else if (caller == CALLER_CONTEXT)
        add(m, "the bottom of a coroutine stack: the context's function did not catch it");
    else
        add(m, "outside the chain");
}

[[noreturn]] static void raise_core(const void *tag, const char *name, const void *payload, unsigned long size) {
    struct thread *t = &th;
    unsigned long secret = secret_value();
    if (size > NYANCC_UNWIND_PAYLOAD_MAX)
        fatal2("raise of ", name, ": the payload is larger than 256 bytes\n");
    unsigned char here;
    unsigned long below = (unsigned long)&here;
    rec_t *last = 0;
    rec_t *target = 0;
    try_t *found = 0;
    long match = 0;
    for (rec_t *r = t->head; r; r = (rec_t *)r->prev) {
        const char *why = invalid_record(t, r, below, secret);
        if (why)
            corrupted(why, last);
        if (r->padding) {
            struct message m = {{0}, 0};
            add(&m, "nyancc: unwind: double fault: raise of ");
            add(&m, name ? name : "?");
            add(&m, " while a clean-up of '");
            add(&m, r->name ? r->name : "?");
            add(&m, "' is running during an unwind, and no try inside the clean-up catches it");
            stop(&m);
        }
        unsigned long guard = 0;
        for (try_t *f = (try_t *)r->trys; f; f = (try_t *)f->prev) {
            if (++guard > 4096)
                fatal("a function's try list is cyclic or corrupted\n");
            if ((unsigned long)f & WORD_ALIGN_MASK || (unsigned long)f < below || (unsigned long)f > hi_limit(t) || f->self != (unsigned long)f || f->check != try_check(f, secret) || f->rec != (unsigned long)r)
                corrupted("a try frame fails validation", last);
            if (f->mode != NYANCC_TRY_ACTIVE && f->mode != NYANCC_TRY_HANDLING)
                corrupted("a try frame has an invalid mode", last);
            if (f->mode != NYANCC_TRY_ACTIVE)
                continue; /* in its own handler: a raise there is not caught by its own try */
            if (f->ntags < 0 || f->ntags > 8)
                corrupted("a try frame has an invalid clause count", last);
            for (long i = 0; i < f->ntags; i++) {
                if (f->tags[i] == (unsigned long)tag || f->tags[i] == WILD) {
                    found = f;
                    match = i;
                    break;
                }
            }
            if (found)
                break;
        }
        if (found) {
            target = r;
            break;
        }
        if ((r->kind & KINDMASK) == BOUNDARY) {
            struct message m = {{0}, 0};
            add(&m, "nyancc: unwind: raise of ");
            add(&m, name ? name : "?");
            add(&m, " reached a boundary: '");
            add(&m, r->name ? r->name : "?");
            add_caller(&m, r->kind >> CALLER_SHIFT);
            add(&m, " (no clean-up has run)");
            stop(&m);
        }
        last = r;
        below = (unsigned long)r;
    }
    if (!found) {
        struct message m = {{0}, 0};
        add(&m, "nyancc: unwind: raise of ");
        add(&m, name ? name : "?");
        add(&m, ": no handler in this thread's chain (no clean-up has run)");
        stop(&m);
    }
    long slot = 0;
    while (slot < MAXSLOT && (t->busy >> slot & 1))
        slot++;
    if (slot == MAXSLOT)
        fatal2("raise of ", name, ": more than 8 exceptions are in flight or being handled\n");
    t->busy |= 1UL << slot;
    t->tag[slot] = tag;
    t->tag_name[slot] = name;
    t->size[slot] = size;
    copy(t->slot[slot], payload, size);
    found->match = match;
    enter_pad(t, t->head, target, found, slot);
}

[[noreturn]] void __nyancc_raise(const void *tag, const char *name, const void *payload, unsigned long size) {
    raise_core(tag, name, payload, size);
}

[[noreturn]] void __nyancc_reraise(void *fp) {
    try_t *f = fp;
    unsigned long secret = secret_value();
    if (f->self != (unsigned long)f || f->check != try_check(f, secret))
        fatal("reraise: the try frame is corrupted\n");
    if (f->mode != NYANCC_TRY_HANDLING)
        fatal("reraise outside a handler\n");
    struct thread *t = &th;
    long slot = f->slot;
    if (slot < 0 || slot >= MAXSLOT)
        fatal("reraise: the try frame's payload slot is invalid\n");
    /* The copy goes to a new slot: the one the handler holds stays valid until
       the handler's frame is left. */
    unsigned char copyof[NYANCC_UNWIND_PAYLOAD_MAX];
    copy(copyof, t->slot[slot], t->size[slot]);
    raise_core(t->tag[slot], t->tag_name[slot], copyof, t->size[slot]);
}

/* longjmp integration (library/setjmp.c).  The chain head and the scope state
   of its record are saved at every setjmp.  A longjmp may only be taken when
   they are unchanged: otherwise it would discard records, and with them
   clean-ups that were registered after the setjmp. */
void __nyancc_chain_snapshot(jword *head, jword *state) {
    rec_t *h = th.head;
    *head = (jword)h;
    *state = h ? (jword)h->state : 0;
}

void __nyancc_chain_check(jword head, jword state) {
    struct thread *t = &th;
    rec_t *h = t->head;
    if ((jword)h == head) {
        if (h && !(h->kind & PLAIN) && (jword)h->state != state)
            fatal2("longjmp would skip clean-up scopes of '", h->name, "' (scopes opened since the setjmp are still active)\n");
        return;
    }
    unsigned long secret = secret_value();
    unsigned long skipped = 0;
    unsigned long below = (unsigned long)&secret;
    struct message names = {{0}, 0};
    int found = 0;
    for (rec_t *r = h; r && skipped < 4096; r = (rec_t *)r->prev) {
        if ((jword)r == head) {
            found = 1;
            break;
        }
        const char *why = invalid_record(t, r, below, secret);
        if (why)
            corrupted(why, 0);
        below = (unsigned long)r;
        if (r->kind & PLAIN)
            continue; /* a boundary with no scopes: nothing to run, only the head to restore */
        if (skipped++ < 4) {
            if (skipped > 1)
                add(&names, ", ");
            add(&names, "'");
            add(&names, r->name ? r->name : "?");
            add(&names, "'");
        }
    }
    if (!found && head != 0)
        fatal("longjmp: the record that was current at the setjmp is not in the chain (its function has returned, or the chain was changed by a native jump)\n");
    if (skipped == 0) {
        /* Only records without scopes were discarded (a signal handler, a
           callback): the chain goes back to what it was at the setjmp. */
        t->head = (rec_t *)head;
        return;
    }
    names.text[names.length] = 0;
    struct message m = {{0}, 0};
    add(&m, "nyancc: unwind: longjmp would skip ");
    add_number(&m, skipped);
    add(&m, skipped == 1 ? " clean-up scope: " : " clean-up scopes: ");
    add(&m, names.text);
    if (skipped > 4)
        add(&m, ", ...");
    stop(&m);
}

/* Interposed native longjmp (library/setjmp.c, NYANCC_INTERPOSE): libc's longjmp,
   _longjmp, siglongjmp or __longjmp_chk was called with a buffer nyancc did not
   make, and target is the stack pointer that buffer restores.  Libc may take
   the jump only if it discards no record: every record below target belongs
   to a frame the jump leaves.  A record without scopes (a callback's plain
   boundary) is dropped, as nyancc's own longjmp drops it; a record with scopes
   stops the program.  Returns when the jump is
   safe, with the head moved back to the first record that stays. */
void __nyancc_native_jump_check(unsigned long target, const char *name) {
    struct thread *t = &th;
    rec_t *h = t->head;
    if (!h)
        return;
    if (t->ctx_id != 0 && (target < t->ctx_lo || target >= t->ctx_hi)) {
        struct message m = {{0}, 0};
        add(&m, "nyancc: unwind: native ");
        add(&m, name);
        add(&m, " to a frame outside the coroutine stack that is running (the jmp_buf was made by libc's setjmp on another stack; nyancc cannot tell which clean-up scopes it would skip)");
        stop(&m);
    }
    unsigned long secret = secret_value();
    unsigned long skipped = 0;
    unsigned long below = (unsigned long)&secret;
    struct message names = {{0}, 0};
    rec_t *r = h;
    for (; r && (unsigned long)r < target && skipped < 4096; r = (rec_t *)r->prev) {
        const char *why = invalid_record(t, r, below, secret);
        if (why)
            corrupted(why, 0);
        below = (unsigned long)r;
        if (r->kind & PLAIN)
            continue;
        if (skipped++ < 4) {
            if (skipped > 1)
                add(&names, ", ");
            add(&names, "'");
            add(&names, r->name ? r->name : "?");
            add(&names, "'");
        }
    }
    if (skipped) {
        names.text[names.length] = 0;
        struct message m = {{0}, 0};
        add(&m, "nyancc: unwind: native ");
        add(&m, name);
        add(&m, " would skip ");
        add_number(&m, skipped);
        add(&m, skipped == 1 ? " clean-up scope: " : " clean-up scopes: ");
        add(&m, names.text);
        if (skipped > 4)
            add(&m, ", ...");
        add(&m, " (the jmp_buf was made by libc's setjmp, so nyancc cannot run them; jump with a buffer made by nyancc's setjmp)");
        stop(&m);
    }
    t->head = r; /* only plain boundaries were left: nothing to run, drop them */
}

/* -funwind-longjmp (docs/DESIGN-unwind.md, "longjmp"): a longjmp that would
   skip records runs their clean-ups the way phase two of a raise does, then
   resumes the buffer.

   Phase one (__nyancc_longjmp_unwind) walks the chain from the head to the
   record that was current at the setjmp and checks everything before any
   clean-up runs, so a refusal leaves every frame intact: every record is
   valid, none of the records that would be left is in the middle of a
   clean-up of an unwind (a double fault), and no boundary with scopes of its
   own is crossed (except a signal handler's own entry, when the jump leaves a
   handler: the thunk of library/signal.c marks it).
   Phase two reuses the landing pads: each record is resumed with stop 0 (the
   target record with the scope state saved at the setjmp), and
   __nyancc_unwind_next hands over to longjmp_next, which goes on to the next
   record and, at the end, calls the finish function the caller of
   __nyancc_longjmp_unwind gave (library/setjmp.c: the signal-mask restore and the
   resume).  What the unwind has to remember between two records is in one of
   the eight payload slots (the claim is the same bit mask a raise uses), and
   the record being run points to it with uw_slot, uw_try being 0 (an unwind
   of a try has a try frame there).

   This code is in every build of the library; only library/setjmp.c, built
   with NYANCC_UNWIND_LONGJMP, calls it.  So the copies of one link unit that
   the linker keeps can never disagree about what a record means. */
#define LJ_LEAVES_HANDLER 1UL

struct lj_request {
    void *env;
    jword head, state;
    long value;
    unsigned long flags;
    void (*finish)(void *, int, unsigned long);
};

/* A record whose landing pad a longjmp runs.  Not run: a record with no pad,
   and the plain boundary of a callback, a signal handler or a context, which
   a longjmp may discard as it always could (a VLA of such a function is not
   released). */
static int lj_runs(const rec_t *r) {
    if (r->kind & PADLESS)
        return 0;
    return !((r->kind & KINDMASK) == BOUNDARY && (r->kind & PLAIN));
}

[[noreturn]] static void lj_enter(struct thread *t, rec_t *r, rec_t *target, long slot, long stop) {
    r->uw_rec = (unsigned long)target;
    r->uw_try = 0;
    r->uw_slot = slot;
    r->stop = stop;
    r->padding = 1;
    t->head = r;
    __nyancc_resume(r->resume, 1, key_value());
}

[[noreturn]] static void lj_finish(struct thread *t, rec_t *target, long slot) {
    struct lj_request req = *(struct lj_request *)t->slot[slot];
    t->busy &= ~(1UL << slot);
    t->head = target;
    req.finish(req.env, (int)req.value, req.flags);
    fatal("longjmp: the resume returned\n");
}

/* Go on with the record cur (the one after the record below), skipping what a
   longjmp discards, until a record whose pad has to run or the target. */
[[noreturn]] static void lj_continue(struct thread *t, rec_t *cur, unsigned long below, long slot, unsigned long secret, const rec_t *last) {
    struct lj_request *q = (struct lj_request *)t->slot[slot];
    rec_t *target = (rec_t *)q->head;
    for (;;) {
        if (!cur) {
            if (target)
                fatal("longjmp: the unwind ran out of records before reaching the record of the setjmp\n");
            lj_finish(t, 0, slot);
        }
        const char *why = invalid_record(t, cur, below, secret);
        if (why)
            corrupted(why, last);
        if (cur == target) {
            if (!(cur->kind & PADLESS) && (jword)cur->state != q->state)
                lj_enter(t, cur, target, slot, (long)q->state);
            lj_finish(t, target, slot);
        }
        if (lj_runs(cur))
            lj_enter(t, cur, target, slot, 0);
        last = cur;
        below = (unsigned long)cur;
        cur = (rec_t *)cur->prev;
    }
}

/* Called by __nyancc_unwind_next when the pad of r, run for a longjmp, ended. */
[[noreturn]] static void longjmp_next(struct thread *t, rec_t *r, unsigned long secret) {
    long slot = r->uw_slot;
    if (slot < 0 || slot >= MAXSLOT || !(t->busy >> slot & 1))
        fatal("longjmp: the unwind's request slot is invalid\n");
    struct lj_request *q = (struct lj_request *)t->slot[slot];
    if (r->uw_rec != (unsigned long)q->head)
        fatal("longjmp: the unwind's target record changed during the unwind\n");
    if (r->state != r->stop) {
        if ((jword)r == q->head)
            fatal2("longjmp: the scope that was active at the setjmp in '", r->name, "' has already been left (the jump would re-enter it)\n");
        fatal2("the landing pad of '", r->name, "' ended with a scope state that is not the target's\n");
    }
    r->padding = 0;
    if ((jword)r == q->head)
        lj_finish(t, r, slot);
    lj_continue(t, (rec_t *)r->prev, (unsigned long)r, slot, secret, r);
}

/* The longjmp itself: head and state are the saved chain head and scope state
   of the buffer.  Returns only when nothing has to run (the head is then
   restored); otherwise the clean-ups run and finish(env, value, flags) is
   called with the chain set to the saved head. */
void __nyancc_longjmp_unwind(jword head, jword state, void *env, int value, unsigned long flags, void (*finish)(void *, int, unsigned long)) {
    struct thread *t = &th;
    unsigned long secret = secret_value();
    unsigned long below = (unsigned long)&secret;
    rec_t *target = (rec_t *)head;
    rec_t *last = 0;
    t->entry = 0; /* a handler that jumps out never returns to its thunk */
    unsigned long run = 0;
    rec_t *r = t->head;
    for (; r && r != target; r = (rec_t *)r->prev) {
        const char *why = invalid_record(t, r, below, secret);
        if (why)
            corrupted(why, last);
        below = (unsigned long)r;
        last = r;
        if (!lj_runs(r))
            continue;
        if (r->padding) {
            struct message m = {{0}, 0};
            add(&m, "nyancc: unwind: double fault: longjmp out of a clean-up of '");
            add(&m, r->name ? r->name : "?");
            add(&m, "' that is running during an unwind (no clean-up has run)");
            stop(&m);
        }
        if ((r->kind & KINDMASK) == BOUNDARY && !((flags & LJ_LEAVES_HANDLER) && (r->kind & HANDLER))) {
            struct message m = {{0}, 0};
            add(&m, "nyancc: unwind: longjmp would cross a boundary with clean-up scopes: '");
            add(&m, r->name ? r->name : "?");
            add_caller(&m, r->kind >> CALLER_SHIFT);
            add(&m, " (no clean-up has run)");
            stop(&m);
        }
        run++;
    }
    if (target && !r)
        fatal("longjmp: the record that was current at the setjmp is not in the chain (its function has returned, or the chain was changed by a native jump)\n");
    int target_runs = 0;
    if (target) {
        const char *why = invalid_record(t, target, below, secret);
        if (why)
            corrupted(why, last);
        target_runs = !(target->kind & PADLESS) && (jword)target->state != state;
        if (target_runs && target->padding) {
            struct message m = {{0}, 0};
            add(&m, "nyancc: unwind: double fault: longjmp in a clean-up of '");
            add(&m, target->name ? target->name : "?");
            add(&m, "' that is running during an unwind would leave a scope the unwind has not finished with (no clean-up has run)");
            stop(&m);
        }
    }
    if (!run && !target_runs) {
        t->head = target;
        return;
    }
    long slot = 0;
    while (slot < MAXSLOT && (t->busy >> slot & 1))
        slot++;
    if (slot == MAXSLOT)
        fatal("longjmp: more than 8 exceptions and longjmps are in flight or being handled\n");
    t->busy |= 1UL << slot;
    struct lj_request *q = (struct lj_request *)t->slot[slot];
    q->env = env;
    q->head = head;
    q->state = state;
    q->value = value;
    q->flags = flags;
    q->finish = finish;
    lj_continue(t, t->head, (unsigned long)&secret, slot, secret, 0);
}

/* Contexts (library/context.c).  Each context has its own chain: the head,
   the highest record address and the stack identity and range travel with
   the context.  A switch saves the outgoing state in the ucontext_t and
   installs the incoming one, so the guards above always check against the
   stack that is running.  Stack identity 0 is the thread's own stack, whose
   range is not known (lo and top are 0). */
struct __nyancc_ctx_state {
    jword head, hi, state, id, lo, top;
};

void __nyancc_ctx_get(struct __nyancc_ctx_state *s) {
    rec_t *h = th.head;
    s->head = (jword)h;
    s->hi = th.hi;
    s->state = h ? (jword)h->state : 0;
    s->id = th.ctx_id;
    s->lo = th.ctx_lo;
    s->top = th.ctx_hi;
}

void __nyancc_ctx_set(const struct __nyancc_ctx_state *s) {
    th.hi = s->hi;
    th.ctx_id = s->id;
    th.ctx_lo = s->lo;
    th.ctx_hi = s->top;
    th.head = (rec_t *)s->head;
}

unsigned long __nyancc_ctx_stack_id(void) {
    return th.ctx_id;
}

/* The bottom of a coroutine stack: a plain boundary record that remembers
   it was made by makecontext.  A raise that reaches it with no handler
   before it stops the program. */
void __nyancc_ctx_boundary(void *rp, const char *name) {
    fill(rp, &th, BOUNDARY | PLAIN | PADLESS | CALLER_CONTEXT << CALLER_SHIFT, name, secret_value());
}

/* The status form of a raise, for Go-ABI functions (docs/STUDY-go-abi.md,
   step 8).  A go_abi function that can raise or catch gets a hidden context
   block in C memory (a goroutine stack moves, so nothing about an exception
   can live in a frame): the status word, the stack of active try statements
   with their clause tags, and the in-flight tag and payload.  Phase one is
   done here, on that stack, before any clean-up runs; the generated code then
   returns through its exit ladder, running clean-ups, until it reaches the try
   statement that is the target.  The layout is shared with lower_go_unwind.go. */
struct go_entry {
    unsigned long mode; /* 0 free, NYANCC_TRY_ACTIVE or NYANCC_TRY_HANDLING */
    unsigned long ntags;
    unsigned long tags[8];
};

struct go_ctx {
    unsigned long status;
    unsigned long handlers;
    unsigned long target;
    unsigned long match;
    const void *tag;
    const char *name;
    unsigned long size;
    unsigned long unwinding;
    unsigned char payload[NYANCC_UNWIND_PAYLOAD_MAX];
    struct go_entry entries[32];
};

static void go_raise_core(struct go_ctx *c, const void *tag, const char *name, const void *payload, unsigned long size, int late) {
    if (size > NYANCC_UNWIND_PAYLOAD_MAX)
        fatal2("raise of ", name, ": the payload is larger than 256 bytes\n");
    if (c->unwinding) {
        struct message m = {{0}, 0};
        add(&m, "nyancc: unwind: double fault: raise of ");
        add(&m, name ? name : "?");
        add(&m, " while a clean-up runs during an unwind (a raise in such a clean-up is not supported in Go-ABI functions)");
        stop(&m);
    }
    if (c->handlers > 32)
        fatal("the context of a Go-ABI function is corrupted\n");
    for (unsigned long i = c->handlers; i-- > 0;) {
        struct go_entry *e = &c->entries[i];
        if (e->mode != NYANCC_TRY_ACTIVE)
            continue; /* in its own handler: a raise there is not caught by its own try */
        for (unsigned long j = 0; j < e->ntags && j < 8; j++) {
            if (e->tags[j] == (unsigned long)tag || e->tags[j] == WILD) {
                copy(c->payload, payload, size);
                c->tag = tag;
                c->name = name;
                c->size = size;
                c->target = i;
                c->match = j;
                c->status = 1;
                return;
            }
        }
    }
    struct message m = {{0}, 0};
    add(&m, "nyancc: unwind: raise of ");
    add(&m, name ? name : "?");
    add(&m, late ? ": no handler in the Go-ABI functions that called the C code (the clean-ups of its frames have run)" : ": no handler in this thread's chain (no clean-up has run)");
    stop(&m);
}

void __nyancc_go_raise(void *ctx, const void *tag, const char *name, const void *payload, unsigned long size) {
    go_raise_core(ctx, tag, name, payload, size, 0);
}

/* reraise: the handler's try frame still holds the exception in the context. */
void __nyancc_go_reraise(void *ctx) {
    struct go_ctx *c = ctx;
    unsigned char copyof[NYANCC_UNWIND_PAYLOAD_MAX];
    if (c->size > NYANCC_UNWIND_PAYLOAD_MAX)
        fatal("reraise: the context of a Go-ABI function is corrupted\n");
    copy(copyof, c->payload, c->size);
    go_raise_core(c, c->tag, c->name, copyof, c->size, 0);
}

/* An exception reached the Go-visible entry of a go_abi function with no
   handler in the Go-ABI frames above it. */
void __nyancc_go_ctx_done(void *ctx) {
    struct go_ctx *c = ctx;
    if (c->status) {
        struct message m = {{0}, 0};
        add(&m, "nyancc: unwind: raise of ");
        add(&m, c->name ? c->name : "?");
        add(&m, " reached the Go entry of a Go-ABI function with no handler (the clean-ups of the Go-ABI frames have run)");
        stop(&m);
    }
}

[[noreturn]] void __nyancc_go_try_overflow(void) {
    fatal("more than 32 try statements are active in Go-ABI functions\n");
}

[[noreturn]] void __nyancc_go_try_nomatch(void) {
    fatal("handler entered but no catch clause matched (the try frame was corrupted)\n");
}

/* The gate (library/unwind_go.c) caught an exception that C-ABI code raised: the
   try frame holds the handler's slot in the thread's table.  Move the exception
   into the context of the Go-ABI function and find its handler there. */
void __nyancc_go_adopt(void *fp, void *ctx) {
    try_t *f = fp;
    struct thread *t = &th;
    long slot = f->slot;
    if (f->mode != NYANCC_TRY_HANDLING || slot < 0 || slot >= MAXSLOT)
        fatal("the gate of a Go-ABI call caught nothing\n");
    unsigned char copyof[NYANCC_UNWIND_PAYLOAD_MAX];
    unsigned long size = t->size[slot];
    if (size > NYANCC_UNWIND_PAYLOAD_MAX)
        fatal("the gate of a Go-ABI call caught a payload that is too large\n");
    copy(copyof, t->slot[slot], size);
    go_raise_core(ctx, t->tag[slot], t->tag_name[slot], copyof, size, 1);
}
