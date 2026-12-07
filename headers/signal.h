/* N3220 signal handling interface for Linux glibc on LP64 targets and 386, and the
   part of POSIX that a signal handler needs to be written and tested:
   sigaction, the signal-set functions, sigprocmask, kill, the POSIX signal
   numbers (identical on Linux x86-64 and arm64) and siginfo_t.  The
   declarations keep glibc's layouts (struct sigaction is 152 bytes).

   nyancc checks signal handlers (docs/DESIGN-unwind.md 2.4): a function passed to
   signal or sigaction, stored in sa_handler or sa_sigaction, or marked
   [[nyancc::signal_handler]] may only call async-signal-safe functions.  Mark a
   function [[nyancc::async_signal_safe]] to assert that it is, and
   [[nyancc::async_signal_unsafe]] to forbid calling it from a handler. */
#ifndef __NYANCC_SIGNAL_H
#define __NYANCC_SIGNAL_H

typedef int sig_atomic_t;

#if !defined(__NYANCC_SIGSET_T) && !defined(__sigset_t_defined)
#define __NYANCC_SIGSET_T
#define __sigset_t_defined 1
#ifndef ____sigset_t_defined
#define ____sigset_t_defined
typedef struct {
    unsigned long int __val[1024 / (8 * sizeof(unsigned long int))];
} __sigset_t;
#endif
typedef __sigset_t sigset_t;
#endif

#ifndef __NYANCC_PID_T
#define __NYANCC_PID_T
typedef int pid_t;
#endif

#define SIG_DFL ((void (*)(int))0)
#define SIG_IGN ((void (*)(int))1)
#define SIG_ERR ((void (*)(int))-1)

#define SIGHUP 1
#define SIGINT 2
#define SIGQUIT 3
#define SIGILL 4
#define SIGTRAP 5
#define SIGABRT 6
#define SIGBUS 7
#define SIGFPE 8
#define SIGKILL 9
#define SIGUSR1 10
#define SIGSEGV 11
#define SIGUSR2 12
#define SIGPIPE 13
#define SIGALRM 14
#define SIGTERM 15
#define SIGCHLD 17
#define SIGCONT 18
#define SIGSTOP 19
#define SIGTSTP 20
#define SIGTTIN 21
#define SIGTTOU 22
#define SIGURG 23
#define SIGXCPU 24
#define SIGXFSZ 25
#define SIGVTALRM 26
#define SIGPROF 27
#define SIGWINCH 28
#define SIGPOLL 29
#define SIGIO SIGPOLL
#define SIGPWR 30
#define SIGSTKFLT 16
#define SIGSYS 31

#define SA_NOCLDSTOP 1
#define SA_NOCLDWAIT 2
#define SA_SIGINFO 4
#define SA_ONSTACK 0x08000000
#define SA_RESTART 0x10000000
#define SA_NODEFER 0x40000000
#define SA_RESETHAND 0x80000000

#define SIG_BLOCK 0
#define SIG_UNBLOCK 1
#define SIG_SETMASK 2

#ifndef __siginfo_t_defined
#define __siginfo_t_defined 1
/* glibc's siginfo_t on LP64, member for member (a unit with glibc's <signal.h>
   links with the bundled library units that include this one). sigval is
   glibc's name for the default feature level. */
union sigval { int sival_int; void *sival_ptr; };
typedef union sigval __sigval_t;
typedef __sigval_t sigval_t;
#define __sigval_t_defined
#define ____sigval_t_defined 1
typedef struct {
    int si_signo;
    int si_errno;
    int si_code;
#if !defined(__ILP32__)
    int __pad0;
#endif
    union {
        int _pad[(128 / sizeof(int)) - (sizeof(void *) == 8 ? 4 : 3)];
        struct {
            pid_t si_pid;
            unsigned int si_uid;
        } _kill;
        struct {
            int si_tid;
            int si_overrun;
            __sigval_t si_sigval;
        } _timer;
        struct {
            pid_t si_pid;
            unsigned int si_uid;
            __sigval_t si_sigval;
        } _rt;
        struct {
            pid_t si_pid;
            unsigned int si_uid;
            int si_status;
            long si_utime;
            long si_stime;
        } _sigchld;
        struct {
            void *si_addr;
            short int si_addr_lsb;
            union {
                struct {
                    void *_lower;
                    void *_upper;
                } _addr_bnd;
                unsigned int _pkey;
            } _bounds;
        } _sigfault;
        struct {
            long si_band;
            int si_fd;
        } _sigpoll;
        struct {
            void *_call_addr;
            int _syscall;
            unsigned int _arch;
        } _sigsys;
    } _sifields;
} siginfo_t;
#define si_pid _sifields._kill.si_pid
#define si_uid _sifields._kill.si_uid
#define si_timerid _sifields._timer.si_tid
#define si_overrun _sifields._timer.si_overrun
#define si_status _sifields._sigchld.si_status
#define si_utime _sifields._sigchld.si_utime
#define si_stime _sifields._sigchld.si_stime
#define si_value _sifields._rt.si_sigval
#define si_int _sifields._rt.si_sigval.sival_int
#define si_ptr _sifields._rt.si_sigval.sival_ptr
#define si_addr _sifields._sigfault.si_addr
#define si_addr_lsb _sifields._sigfault.si_addr_lsb
#define si_lower _sifields._sigfault._bounds._addr_bnd._lower
#define si_upper _sifields._sigfault._bounds._addr_bnd._upper
#define si_pkey _sifields._sigfault._bounds._pkey
#define si_band _sifields._sigpoll.si_band
#define si_fd _sifields._sigpoll.si_fd
#define si_call_addr _sifields._sigsys._call_addr
#define si_syscall _sifields._sigsys._syscall
#define si_arch _sifields._sigsys._arch
#endif

/* glibc's spelling, so that a unit that includes glibc's <signal.h> links with
   the bundled library units: the union is a named member and the handler
   names are macros for its members. */
struct sigaction {
    union {
        void (*sa_handler)(int);
        void (*sa_sigaction)(int, siginfo_t *, void *);
    } __sigaction_handler;
    sigset_t sa_mask;
    int sa_flags;
    void (*sa_restorer)(void);
};
#define sa_handler __sigaction_handler.sa_handler
#define sa_sigaction __sigaction_handler.sa_sigaction

void (*signal(int, void (*)(int)))(int);
int raise(int);
int sigaction(int, const struct sigaction *restrict, struct sigaction *restrict);
int sigemptyset(sigset_t *);
int sigfillset(sigset_t *);
int sigaddset(sigset_t *, int);
int sigdelset(sigset_t *, int);
int sigismember(const sigset_t *, int);
int sigprocmask(int, const sigset_t *restrict, sigset_t *restrict);
int sigsuspend(const sigset_t *);
int sigpending(sigset_t *);
int kill(pid_t, int);

#endif
