/* POSIX user contexts (getcontext, setcontext, makecontext, swapcontext) on
   nyancc's own implementation: docs/DESIGN-unwind.md, 3.3.  This is a POSIX
   header, not an ISO one.

   The four names are compiler built-ins on nyanjit's checkpoint operations
   (getcontext and swapcontext return twice, like setjmp).  Consequences:

   - their addresses cannot be taken and they cannot be called through a
     pointer (compile-time errors);
   - a ucontext_t must be filled in by nyancc: a context made by the C library
     is refused at run time (the magic does not match), and so is one that
     was saved on another thread, one whose function has finished, and one
     whose stack range does not contain the saved stack pointer;
   - makecontext takes at most 6 int arguments, needs a stack of at least
     NYANCC_UCONTEXT_STACK_MIN bytes and fails stop on a null or too small
     uc_stack;
   - each context has its own chain of clean-up records (<stdunwind.h>); the
     bottom of a context's stack is a boundary, so a raise that nothing in
     the coroutine catches stops the program with a message;
   - longjmp to a jmp_buf saved in another context fails stop;
   - the signal mask is saved and restored on every switch, as POSIX says;
     -fucontext-no-sigmask skips that system call and leaves uc_sigmask
     unspecified.

   The layout keeps glibc's size and alignment for the target, with uc_link,
   uc_stack and uc_sigmask where POSIX puts them; uc_mcontext is nyancc's. */
#ifndef __NYANCC_UCONTEXT_H
#define __NYANCC_UCONTEXT_H

#include <stddef.h>

#define NYANCC_UCONTEXT_STACK_MIN 8192

#ifndef __NYANCC_STACK_T
#define __NYANCC_STACK_T
typedef struct {
    void *ss_sp;
    int ss_flags;
    size_t ss_size;
} stack_t;
#endif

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

/* nyancc's machine context.  __record is nyanjit's resume record. */
struct __nyancc_mcontext {
#if defined(__ILP32__)
    /* glibc's i386 mcontext_t is 88 bytes: words of four bytes, nyanjit's
       record is three of them. */
    unsigned int __record[3];
    unsigned int __magic;       /* magic ^ address of the ucontext_t */
    unsigned int __thread;      /* address of the creating thread's token */
    unsigned int __state;       /* 1 made, 2 saved, 3 finished, 4 running */
    unsigned int __frame;       /* an address in the saved frame, or the stack top */
    unsigned int __stack_id;    /* identity of the stack it lives on (0: the thread's own) */
    unsigned int __stack_lo;    /* the stack range, 0 and 0 when unknown */
    unsigned int __stack_hi;
    unsigned int __chain_head;  /* unwind chain of this context (stdunwind.h) */
    unsigned int __chain_hi;
    unsigned int __chain_state;
    void (*__fn)(void);         /* makecontext's function and arguments */
    unsigned int __argc;
    int __args[6];
    unsigned int __reserved[1];
#else
    unsigned long long __record[3];
    unsigned long long __magic;       /* magic ^ address of the ucontext_t */
    unsigned long long __thread;      /* address of the creating thread's token */
    unsigned long long __state;       /* 1 made, 2 saved, 3 finished, 4 running */
    unsigned long long __frame;       /* an address in the saved frame, or the stack top */
    unsigned long long __stack_id;    /* identity of the stack it lives on (0: the thread's own) */
    unsigned long long __stack_lo;    /* the stack range, 0 and 0 when unknown */
    unsigned long long __stack_hi;
    unsigned long long __chain_head;  /* unwind chain of this context (stdunwind.h) */
    unsigned long long __chain_hi;
    unsigned long long __chain_state;
    void (*__fn)(void);               /* makecontext's function and arguments */
    unsigned long long __argc;
    long long __args[6];
#endif
#if defined(__ILP32__)
    /* the reserved word is above */
#elif defined(__NYANCC_LONG_DOUBLE_BINARY128__)
    unsigned char __reserved[4216];
#elif defined(__NYANCC_LONG_DOUBLE_X87__)
    unsigned char __reserved[88];
#else
#error ucontext.h requires the glibc AMD64 or Arm64 ucontext_t ABI
#endif
};

#if defined(__ILP32__)
/* glibc's i386 ucontext_t: uc_mcontext (88 bytes) precedes uc_sigmask, and
   __fpregs_mem and __ssp follow it. */
typedef struct ucontext_t {
    unsigned long uc_flags;
    struct ucontext_t *uc_link;
    stack_t uc_stack;
    struct __nyancc_mcontext uc_mcontext;
    sigset_t uc_sigmask;
    unsigned char __glibc_reserved[128];
} ucontext_t;
_Static_assert(sizeof(ucontext_t) == 364 && _Alignof(ucontext_t) == 4, "ucontext_t must keep glibc's size");
#elif defined(__NYANCC_LONG_DOUBLE_BINARY128__)
typedef struct ucontext_t {
    unsigned long uc_flags;
    struct ucontext_t *uc_link;
    stack_t uc_stack;
    sigset_t uc_sigmask;
    _Alignas(16) struct __nyancc_mcontext uc_mcontext;
} ucontext_t;
_Static_assert(sizeof(ucontext_t) == 4560 && _Alignof(ucontext_t) == 16, "ucontext_t must keep glibc's size");
#else
typedef struct ucontext_t {
    unsigned long uc_flags;
    struct ucontext_t *uc_link;
    stack_t uc_stack;
    struct __nyancc_mcontext uc_mcontext;
    sigset_t uc_sigmask;
    unsigned char __glibc_reserved[544]; /* __fpregs_mem and __ssp */
} ucontext_t;
_Static_assert(sizeof(ucontext_t) == 968 && _Alignof(ucontext_t) == 8, "ucontext_t must keep glibc's size");
#endif
typedef struct __nyancc_mcontext mcontext_t;

int getcontext(ucontext_t *);
int setcontext(const ucontext_t *);
int swapcontext(ucontext_t *restrict, const ucontext_t *restrict);
void makecontext(ucontext_t *, void (*)(void), int, ...);

/* Library helpers the built-ins call; not for programs. */
unsigned long __nyancc_getcontext_enter(ucontext_t *, void *);
[[noreturn]] void __nyancc_context_switch(const ucontext_t *);
void __nyancc_checkpoint_start(void *, void *, void (*)(void *), unsigned long);

#endif
