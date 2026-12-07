/* The part of the async-signal-safety guard that every program needing it
   links (docs/DESIGN-unwind.md, 2.4): a count of the signal handlers that are
   running, the hooks library/signal.c fills in when the program installs a
   handler through nyancc, and the fail-stop.  It has no thread-local storage and
   no dependency, so a program that only calls qsort, exit or sigsetjmp pays
   for a few words.

   __nyancc_asu_active counts the handlers running in all threads.  While it is
   zero nothing needs to be checked; otherwise the hooks of library/signal.c
   look at the calling thread's own depth. */
long __nyancc_syscall(long, long, long, long, long, long);
#include <stdatomic.h>

static void add_count(volatile long *p, long delta) {
    atomic_fetch_add((_Atomic long *)p, delta);
}

#if defined(__NYANCC_LONG_DOUBLE_BINARY128__)
#define NYANCC_SYS_WRITE 64
#define NYANCC_SYS_EXIT_GROUP 94
#define NYANCC_SYS_TGKILL 131
#define NYANCC_SYS_RT_SIGPROCMASK 135
#define NYANCC_SYS_GETPID 172
#define NYANCC_SYS_GETTID 178
#elif defined(__ILP32__)
/* Linux i386 */
#define NYANCC_SYS_WRITE 4
#define NYANCC_SYS_EXIT_GROUP 252
#define NYANCC_SYS_TGKILL 270
#define NYANCC_SYS_RT_SIGPROCMASK 175
#define NYANCC_SYS_GETPID 20
#define NYANCC_SYS_GETTID 224
#else
#define NYANCC_SYS_WRITE 1
#define NYANCC_SYS_RT_SIGPROCMASK 14
#define NYANCC_SYS_GETPID 39
#define NYANCC_SYS_GETTID 186
#define NYANCC_SYS_TGKILL 234
#define NYANCC_SYS_EXIT_GROUP 231
#endif
#define NYANCC_SIGABRT 6

/* Everything is static and reached through functions: the functions of this
   file are weak copies per object that the linker coalesces, and with them the
   variables (the same arrangement as library/setjmp.c's key). */
static volatile long active;
/* Set by library/signal.c: whether this thread is in a handler (a function
   that stops the program when it is), the same for a pointer that is about to
   be called, and the thread's depth for siglongjmp. */
static void (*volatile slow)(const char *);
static void *(*volatile slow_target)(void *, void **, const char *, unsigned long);
static unsigned long (*volatile get_depth)(void);
static void (*volatile set_depth)(unsigned long);

void __nyancc_asu_install(unsigned long (*get)(void), void (*set)(unsigned long), void (*check)(const char *),
                       void *(*target)(void *, void **, const char *, unsigned long)) {
    get_depth = get;
    set_depth = set;
    slow = check;
    slow_target = target;
}

/* The count of handlers running, all threads: raised before a thread's depth
   and lowered after it. */
void __nyancc_asu_count(long delta) {
    add_count(&active, delta);
}

/* The depth of the calling thread for sigsetjmp and siglongjmp. */
unsigned long __nyancc_asu_depth(void) {
    return get_depth ? get_depth() : 0;
}

void __nyancc_asu_depth_restore(unsigned long depth) {
    if (set_depth)
        set_depth(depth);
}

static unsigned long sys(long number, long a, long b, long c, long d) {
    return __nyancc_syscall(number, a, b, c, d, 0);
}

static unsigned long append(char *buffer, unsigned long length, unsigned long size, const char *s) {
    while (*s && length + 2 < size)
        buffer[length++] = *s++;
    return length;
}

/* One line on standard error written with raw system calls, then SIGABRT
   (unblocked first), so the core file has every frame. */
[[noreturn]] void __nyancc_unwind_fatal(const char *check, const char *details) {
    char text[512];
    unsigned long n = 0;
    n = append(text, n, sizeof text, "nyancc: ");
    n = append(text, n, sizeof text, check);
    n = append(text, n, sizeof text, ": ");
    n = append(text, n, sizeof text, details);
    text[n++] = '\n';
    sys(NYANCC_SYS_WRITE, 2, (long)text, (long)n, 0);
    unsigned long long abort_bit = 1ULL << (NYANCC_SIGABRT - 1); /* the kernel reads eight bytes */
    sys(NYANCC_SYS_RT_SIGPROCMASK, 1, (long)&abort_bit, 0, 8); /* SIG_UNBLOCK */
    long pid = (long)sys(NYANCC_SYS_GETPID, 0, 0, 0, 0);
    long tid = (long)sys(NYANCC_SYS_GETTID, 0, 0, 0, 0);
    sys(NYANCC_SYS_TGKILL, pid, tid, NYANCC_SIGABRT, 0);
    for (;;)
        sys(NYANCC_SYS_EXIT_GROUP, 134, 0, 0, 0);
}

/* The standard failure: a function that is not async-signal-safe was called
   from a signal handler. */
[[noreturn]] void __nyancc_asu_fail(const char *function) {
    char text[300];
    unsigned long n = 0;
    n = append(text, n, sizeof text, "call to '");
    n = append(text, n, sizeof text, function);
    n = append(text, n, sizeof text, "' from a signal handler: it is not async-signal-safe");
    text[n] = 0;
    __nyancc_unwind_fatal("async-signal-safety", text);
}

/* Called before a function that is not async-signal-safe, from code a handler
   can reach in a way the compiler could not see, and by the bundled library
   functions that cannot be used in a handler. */
void __nyancc_asu_check(const char *function) {
    if (active != 0 && slow)
        slow(function);
}

/* The same for a call through a pointer: returns the pointer.  The table
   (functions that are not async-signal-safe and whose address the program
   takes), their NUL-separated names and their number are the compiler's, one
   set per translation unit. */
void *__nyancc_asu_target(void *target, void **table, const char *names, unsigned long count) {
    if (active != 0 && slow_target)
        return slow_target(target, table, names, count);
    return target;
}
