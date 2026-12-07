/* Run-time half of nyancc's async-signal-safety guard (docs/DESIGN-unwind.md,
   2.4).  A program that calls signal or sigaction has those calls bound to
   __nyancc_signal and __nyancc_sigaction below (standard_library.go,
   bindSignalLibrary).  They install, in place of the program's handler, one
   of two entry thunks and remember the program's handler per signal.  The
   thunk
     - saves errno and restores it when the handler returns, so a handler's
       library call cannot clobber the errno of the code it interrupted;
     - raises the thread's handler depth (library/unwind.c) for the duration
       of the handler.  A function that is not async-signal-safe checks the
       depth when it can be reached from a handler in a way the compiler could
       not see (__nyancc_asu_check, __nyancc_asu_target) and stops the program if
       it is set.
   Both wrappers translate the previous handler back, so what signal and
   sigaction report is what the program installed.

   A signal can arrive between the update of the table and the installation of
   the thunk: the table is updated first, so the thunk always finds a handler
   at least as new as itself; the previous handler may run once on the new
   function, which is what a handler replaced while its signal is pending does
   anyway. */
#include <errno.h>
#include <signal.h>

/* library/signal_state.c */
void __nyancc_asu_install(unsigned long (*)(void), void (*)(unsigned long), void (*)(const char *),
                       void *(*)(void *, void **, const char *, unsigned long));
void __nyancc_asu_count(long);
#ifdef NYANCC_UNWIND_LONGJMP
/* library/unwind.c: marks the record the handler pushes as a handler's. */
void __nyancc_unwind_handler_mark(unsigned long);
#define MARK_HANDLER(on) __nyancc_unwind_handler_mark(on)
#else
#define MARK_HANDLER(on) ((void)0)
#endif
[[noreturn]] void __nyancc_asu_fail(const char *);

#define SIGNALS 65

/* The number of handlers this thread is inside of. */
static _Thread_local unsigned long depth_here;

static unsigned long get_depth(void) {
    return depth_here;
}

/* The thread's depth and the count of running handlers move together; the
   count is raised before the depth and lowered after it, so a reader that sees
   a depth above zero also sees a non-zero count. */
static void set_depth(unsigned long depth) {
    unsigned long old = depth_here;
    if (depth > old)
        __nyancc_asu_count((long)(depth - old));
    depth_here = depth;
    if (depth < old)
        __nyancc_asu_count(-(long)(old - depth));
}

static void slow_check(const char *function) {
    if (depth_here != 0)
        __nyancc_asu_fail(function);
}

/* The table of the functions that are not async-signal-safe and whose address
   the program takes, with their NUL-separated names, comes with the call. */
static void *slow_target(void *target, void **table, const char *names, unsigned long count) {
    if (depth_here == 0)
        return target;
    for (unsigned long i = 0; i < count; i++) {
        if (table[i] == target)
            __nyancc_asu_fail(names);
        while (*names++)
            ;
    }
    return target;
}

static void install_hooks(void) {
    __nyancc_asu_install(get_depth, set_depth, slow_check, slow_target);
}

static void (*volatile plain[SIGNALS])(int);
static void (*volatile detailed[SIGNALS])(int, siginfo_t *, void *);

static void thunk(int sig) {
    int saved = errno;
    unsigned long depth = get_depth();
    set_depth(depth + 1);
    void (*handler)(int) = plain[sig];
    if (handler) {
        MARK_HANDLER(1);
        handler(sig);
        MARK_HANDLER(0);
    }
    set_depth(depth);
    errno = saved;
}

static void thunk_info(int sig, siginfo_t *info, void *context) {
    int saved = errno;
    unsigned long depth = get_depth();
    set_depth(depth + 1);
    void (*handler)(int, siginfo_t *, void *) = detailed[sig];
    if (handler) {
        MARK_HANDLER(1);
        handler(sig, info, context);
        MARK_HANDLER(0);
    }
    set_depth(depth);
    errno = saved;
}

static int is_special(void (*h)(int)) {
    return h == SIG_DFL || h == SIG_IGN || h == SIG_ERR;
}

void (*__nyancc_signal(int sig, void (*handler)(int)))(int) {
    if (sig < 1 || sig >= SIGNALS)
        return signal(sig, handler);
    /* Make the thread-local storage the thunk reads exist before a signal
       can arrive (its allocation is not async-signal-safe). */
    install_hooks();
    (void)get_depth();
    MARK_HANDLER(0); /* makes the thread's chain exist before a signal can arrive */
    void (*old_plain)(int) = plain[sig];
    void (*old_detailed)(int, siginfo_t *, void *) = detailed[sig];
    if (!is_special(handler)) {
        plain[sig] = handler;
        detailed[sig] = 0;
    }
    void (*old)(int) = signal(sig, is_special(handler) ? handler : thunk);
    if (old == SIG_ERR) {
        plain[sig] = old_plain;
        detailed[sig] = old_detailed;
        return old;
    }
    if (is_special(handler)) {
        plain[sig] = 0;
        detailed[sig] = 0;
    }
    if (old == thunk)
        return old_plain;
    if (old == (void (*)(int))thunk_info)
        return (void (*)(int))old_detailed;
    return old;
}

int __nyancc_sigaction(int sig, const struct sigaction *restrict act, struct sigaction *restrict oact) {
    if (sig < 1 || sig >= SIGNALS)
        return sigaction(sig, act, oact);
    install_hooks();
    (void)get_depth();
    MARK_HANDLER(0);
    void (*old_plain)(int) = plain[sig];
    void (*old_detailed)(int, siginfo_t *, void *) = detailed[sig];
    struct sigaction copy;
    const struct sigaction *install = act;
    int wrapped = 0;
    if (act && !is_special(act->sa_handler)) {
        copy = *act;
        if (act->sa_flags & SA_SIGINFO) {
            detailed[sig] = act->sa_sigaction;
            plain[sig] = 0;
            copy.sa_sigaction = thunk_info;
        } else {
            plain[sig] = act->sa_handler;
            detailed[sig] = 0;
            copy.sa_handler = thunk;
        }
        install = &copy;
        wrapped = 1;
    }
    int result = sigaction(sig, install, oact);
    if (result != 0) {
        if (wrapped) {
            plain[sig] = old_plain;
            detailed[sig] = old_detailed;
        }
        return result;
    }
    if (act && !wrapped) {
        plain[sig] = 0;
        detailed[sig] = 0;
    }
    if (oact) {
        if (oact->sa_handler == thunk)
            oact->sa_handler = old_plain;
        else if (oact->sa_sigaction == thunk_info)
            oact->sa_sigaction = old_detailed;
    }
    return 0;
}

