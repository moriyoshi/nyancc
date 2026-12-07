#ifndef __NYANCC_WCHAR_TYPE_H
#define __NYANCC_WCHAR_TYPE_H

#if defined(__NYANCC_WCHAR_UNSIGNED__)
typedef unsigned int __nyancc_wchar_t;
#define __NYANCC_WCHAR_MIN 0U
#define __NYANCC_WCHAR_MAX 4294967295U
#elif defined(__NYANCC_WCHAR_LONG__)
typedef long __nyancc_wchar_t;
#define __NYANCC_WCHAR_MIN (-2147483647L - 1L)
#define __NYANCC_WCHAR_MAX 2147483647L
#else
typedef int __nyancc_wchar_t;
#define __NYANCC_WCHAR_MIN (-2147483647 - 1)
#define __NYANCC_WCHAR_MAX 2147483647
#endif
#define __NYANCC_WCHAR_WIDTH 32

#endif
