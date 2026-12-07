/* C non-local jumps.  setjmp, _setjmp and sigsetjmp are compiler built-ins on
   top of nyanjit's checkpoint and resume operations; longjmp, _longjmp and
   siglongjmp are library functions that check the buffer and resume it.  The
   buffer keeps the size and alignment of glibc's LP64 jmp_buf, but its
   contents are nyancc's: a buffer filled in by native code is not readable by
   nyancc's longjmp and the reverse. */
#ifndef __NYANCC_SETJMP_H
#define __NYANCC_SETJMP_H

#define __STDC_VERSION_SETJMP_H__ 202311L

#if defined(__ILP32__)
/* glibc's i386 __jmp_buf_tag is 156 bytes (six registers, the mask flag and
   a 128-byte signal set).  The contents are nyancc's, in words of four
   bytes: nyanjit's resume record is three words (12 bytes) on 386. */
struct __nyancc_jmp_buf {
    unsigned int __record[3];        /* nyanjit resume record */
    unsigned int __magic;            /* magic ^ address of this buffer */
    unsigned int __thread;           /* address of the creating thread's token */
    unsigned int __frame;            /* address inside the setjmp caller's frame */
    unsigned int __mask_was_saved;
    unsigned long long __saved_mask; /* kernel signal mask (sigsetjmp) */
    unsigned int __chain_head;       /* unwind chain head at the setjmp (stdunwind.h) */
    unsigned int __chain_state;      /* scope state of that record */
    unsigned int __stack_id;         /* the context (ucontext.h stack) it was saved in */
    unsigned int __handler_depth;    /* signal handlers the thread was inside of (async-signal-safety guard) */
    unsigned int __reserved[26];
};
#else
struct __nyancc_jmp_buf {
    unsigned long long __record[3];  /* nyanjit resume record, word aligned */
    unsigned long long __magic;      /* magic ^ address of this buffer */
    unsigned long long __thread;     /* address of the creating thread's token */
    unsigned long long __frame;      /* address inside the setjmp caller's frame */
    unsigned long long __mask_was_saved;
    unsigned long long __saved_mask; /* kernel signal mask (sigsetjmp) */
    unsigned long long __chain_head; /* unwind chain head at the setjmp (stdunwind.h) */
    unsigned long long __chain_state; /* scope state of that record */
    unsigned long long __stack_id;   /* the context (ucontext.h stack) it was saved in */
    unsigned long long __handler_depth; /* signal handlers the thread was inside of (async-signal-safety guard) */
#if defined(__NYANCC_LONG_DOUBLE_BINARY128__)
    unsigned long long __reserved[27];
#elif defined(__NYANCC_LONG_DOUBLE_X87__)
    unsigned long long __reserved[13];
#else
#error setjmp.h requires the glibc AMD64 or Arm64 jump buffer ABI
#endif
};
#endif
typedef struct __nyancc_jmp_buf jmp_buf[1];
typedef struct __nyancc_jmp_buf sigjmp_buf[1];

/* Built-ins: they save the caller's frame, not an ordinary function's, and
   are rewritten by the compiler.  The second argument of __nyancc_sigsetjmp says
   whether to save the signal mask.  __nyancc_setjmp_enter is the library helper
   they call to fill in the buffer's header and fetch the resume key.  The
   macro passes bit 0 (save the mask) and bit 1 (made by sigsetjmp), so that
   siglongjmp out of a signal handler can tell a buffer made by sigsetjmp from
   one made by setjmp (docs/DESIGN-unwind.md 2.4). */
int __nyancc_setjmp(struct __nyancc_jmp_buf *);
int __nyancc_sigsetjmp(struct __nyancc_jmp_buf *, int);
unsigned long __nyancc_setjmp_enter(struct __nyancc_jmp_buf *, void *, int);
#define setjmp(env) __nyancc_setjmp(env)
#define _setjmp(env) __nyancc_setjmp(env)
#define sigsetjmp(env, savemask) __nyancc_sigsetjmp(env, (savemask) ? 3 : 2)
[[noreturn]] void longjmp(jmp_buf, int);
[[noreturn]] void _longjmp(jmp_buf, int);
[[noreturn]] void siglongjmp(sigjmp_buf, int);

#endif
