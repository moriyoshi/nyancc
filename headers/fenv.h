/* Floating-point environment ABI for Linux glibc on amd64 and arm64. */
#ifndef __NYANCC_FENV_H
#define __NYANCC_FENV_H
#define __STDC_VERSION_FENV_H__ 202311L

#if defined(__NYANCC_LONG_DOUBLE_X87__)
#define FE_INVALID 0x01
#define FE_DIVBYZERO 0x04
#define FE_OVERFLOW 0x08
#define FE_UNDERFLOW 0x10
#define FE_INEXACT 0x20
#define FE_TONEAREST 0
#define FE_DOWNWARD 0x400
#define FE_UPWARD 0x800
#define FE_TOWARDZERO 0xc00
typedef unsigned short fexcept_t;
typedef struct __nyancc_fenv_t {
    unsigned short __control_word, __reserved1, __status_word, __reserved2;
    unsigned short __tags, __reserved3;
    unsigned int __eip;
    unsigned short __cs_selector;
    unsigned int __opcode:11, __reserved4:5;
    unsigned int __data_offset;
    unsigned short __data_selector, __reserved5;
#if !defined(__ILP32__)
    unsigned int __mxcsr;
#endif
} fenv_t;
typedef struct __nyancc_femode_t {
    unsigned short __control_word, __reserved;
    unsigned int __mxcsr;
} femode_t;
#elif defined(__NYANCC_LONG_DOUBLE_BINARY128__)
#define FE_INVALID 1
#define FE_DIVBYZERO 2
#define FE_OVERFLOW 4
#define FE_UNDERFLOW 8
#define FE_INEXACT 16
#define FE_TONEAREST 0
#define FE_UPWARD 0x400000
#define FE_DOWNWARD 0x800000
#define FE_TOWARDZERO 0xc00000
typedef unsigned int fexcept_t;
typedef struct __nyancc_fenv_t { unsigned int __fpcr, __fpsr; } fenv_t;
typedef unsigned int femode_t;
#else
#error <fenv.h> requires a supported Linux target
#endif
#define FE_ALL_EXCEPT (FE_INVALID | FE_DIVBYZERO | FE_OVERFLOW | FE_UNDERFLOW | FE_INEXACT)
#define FE_DFL_ENV ((const fenv_t *)-1L)
#define FE_DFL_MODE ((const femode_t *)-1L)

int feclearexcept(int);
int fegetexceptflag(fexcept_t *, int);
int feraiseexcept(int);
int fesetexcept(int);
int fesetexceptflag(const fexcept_t *, int);
int fetestexcept(int);
int fetestexceptflag(const fexcept_t *, int);
int fegetround(void);
int fesetround(int);
int fegetenv(fenv_t *);
int feholdexcept(fenv_t *);
int fesetenv(const fenv_t *);
int feupdateenv(const fenv_t *);
int fegetmode(femode_t *);
int fesetmode(const femode_t *);
#endif
