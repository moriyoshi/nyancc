/* Floating-point format limits for the Linux amd64 and arm64 targets. */
#ifndef __NYANCC_FLOAT_H
#define __NYANCC_FLOAT_H
#define __STDC_VERSION_FLOAT_H__ 202311L
#define INFINITY (__nyancc_inff())
#define NAN (__nyancc_nanf())
#define FLT_SNAN (__nyancc_snanf())
#define DBL_SNAN (__nyancc_snan())
#define LDBL_SNAN (__nyancc_snanl())
#define FLT_RADIX 2
#define FLT_EVAL_METHOD 0
#define FLT_ROUNDS (__nyancc_flt_rounds())
#define FLT_MANT_DIG 24
#define DBL_MANT_DIG 53
#define FLT_DECIMAL_DIG 9
#define DBL_DECIMAL_DIG 17
#define FLT_DIG 6
#define DBL_DIG 15
#define FLT_MIN_EXP (-125)
#define DBL_MIN_EXP (-1021)
#define FLT_MIN_10_EXP (-37)
#define DBL_MIN_10_EXP (-307)
#define FLT_MAX_EXP 128
#define DBL_MAX_EXP 1024
#define FLT_MAX_10_EXP 38
#define DBL_MAX_10_EXP 308
#define FLT_MAX 0x1.fffffep+127F
#define DBL_MAX 0x1.fffffffffffffp+1023
#define FLT_NORM_MAX FLT_MAX
#define DBL_NORM_MAX DBL_MAX
#define FLT_EPSILON 0x1p-23F
#define DBL_EPSILON 0x1p-52
#define FLT_MIN 0x1p-126F
#define DBL_MIN 0x1p-1022
#define FLT_TRUE_MIN 0x1p-149F
#define DBL_TRUE_MIN 0x1p-1074
#define FLT_HAS_SUBNORM 1
#define DBL_HAS_SUBNORM 1
#define FLT_IS_IEC_60559 1
#define DBL_IS_IEC_60559 1
#define LDBL_MIN_EXP (-16381)
#define LDBL_MIN_10_EXP (-4931)
#define LDBL_MAX_EXP 16384
#define LDBL_MAX_10_EXP 4932
#define LDBL_MIN 0x1p-16382L
#define LDBL_NORM_MAX LDBL_MAX
#define LDBL_HAS_SUBNORM 1
#define LDBL_IS_IEC_60559 1
#if defined(__NYANCC_LONG_DOUBLE_X87__)
#define LDBL_MANT_DIG 64
#define LDBL_DECIMAL_DIG 21
#define LDBL_DIG 18
#define LDBL_MAX 0x1.fffffffffffffffep+16383L
#define LDBL_EPSILON 0x1p-63L
#define LDBL_TRUE_MIN 0x1p-16445L
#elif defined(__NYANCC_LONG_DOUBLE_BINARY128__)
#define LDBL_MANT_DIG 113
#define LDBL_DECIMAL_DIG 36
#define LDBL_DIG 33
#define LDBL_MAX 0x1.ffffffffffffffffffffffffffffp+16383L
#define LDBL_EPSILON 0x1p-112L
#define LDBL_TRUE_MIN 0x1p-16494L
#else
#error float.h requires a supported long double target
#endif
#define DECIMAL_DIG LDBL_DECIMAL_DIG
#endif
