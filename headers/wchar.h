/* N3220 wide-character facilities for GNU libc on Linux LP64. */
#ifndef __NYANCC_WCHAR_H
#define __NYANCC_WCHAR_H

#include <__nyancc_wchar.h>
#include <__nyancc_wint.h>
#include <__nyancc_mbstate.h>
#include <__nyancc_features.h>

typedef __nyancc_wchar_t wchar_t;
typedef __NYANCC_SIZE_TYPE__ size_t;
#define WCHAR_MIN __NYANCC_WCHAR_MIN
#define WCHAR_MAX __NYANCC_WCHAR_MAX
#define WCHAR_WIDTH __NYANCC_WCHAR_WIDTH
#define NULL ((void *)0)
#define __STDC_VERSION_WCHAR_H__ 202311L

struct _IO_FILE;
struct tm;

int fwprintf(struct _IO_FILE * restrict, const wchar_t * restrict, ...);
int fwscanf(struct _IO_FILE * restrict, const wchar_t * restrict, ...);
int swprintf(wchar_t * restrict, size_t, const wchar_t * restrict, ...);
int swscanf(const wchar_t * restrict, const wchar_t * restrict, ...);
int wprintf(const wchar_t * restrict, ...);
int wscanf(const wchar_t * restrict, ...);
#if defined(__NYANCC_LONG_DOUBLE_X87__) || defined(__NYANCC_LONG_DOUBLE_BINARY128__)
int vfwprintf(struct _IO_FILE * restrict, const wchar_t * restrict, __nyancc_va_list);
int vfwscanf(struct _IO_FILE * restrict, const wchar_t * restrict, __nyancc_va_list);
int vswprintf(wchar_t * restrict, size_t, const wchar_t * restrict, __nyancc_va_list);
int vswscanf(const wchar_t * restrict, const wchar_t * restrict, __nyancc_va_list);
int vwprintf(const wchar_t * restrict, __nyancc_va_list);
int vwscanf(const wchar_t * restrict, __nyancc_va_list);
#endif
wint_t fgetwc(struct _IO_FILE *);
wchar_t *fgetws(wchar_t * restrict, int, struct _IO_FILE * restrict);
wint_t fputwc(wchar_t, struct _IO_FILE *);
int fputws(const wchar_t * restrict, struct _IO_FILE * restrict);
int fwide(struct _IO_FILE *, int);
wint_t getwc(struct _IO_FILE *);
wint_t getwchar(void);
wint_t putwc(wchar_t, struct _IO_FILE *);
wint_t putwchar(wchar_t);
wint_t ungetwc(wint_t, struct _IO_FILE *);
double wcstod(const wchar_t * restrict, wchar_t ** restrict);
float wcstof(const wchar_t * restrict, wchar_t ** restrict);
long double wcstold(const wchar_t * restrict, wchar_t ** restrict);
long wcstol(const wchar_t * restrict, wchar_t ** restrict, int);
long long wcstoll(const wchar_t * restrict, wchar_t ** restrict, int);
unsigned long wcstoul(const wchar_t * restrict, wchar_t ** restrict, int);
unsigned long long wcstoull(const wchar_t * restrict, wchar_t ** restrict, int);
wchar_t *wcscpy(wchar_t * restrict, const wchar_t * restrict);
wchar_t *wcsncpy(wchar_t * restrict, const wchar_t * restrict, size_t);
wchar_t *wmemcpy(wchar_t * restrict, const wchar_t * restrict, size_t);
wchar_t *wmemmove(wchar_t *, const wchar_t *, size_t);
wchar_t *wcscat(wchar_t * restrict, const wchar_t * restrict);
wchar_t *wcsncat(wchar_t * restrict, const wchar_t * restrict, size_t);
int wcscmp(const wchar_t *, const wchar_t *);
int wcscoll(const wchar_t *, const wchar_t *);
int wcsncmp(const wchar_t *, const wchar_t *, size_t);
size_t wcsxfrm(wchar_t * restrict, const wchar_t * restrict, size_t);
#ifdef __NYANCC_POSIX
#include <__nyancc_locale_t.h>
int wcscoll_l(const wchar_t *, const wchar_t *, locale_t);
size_t wcsxfrm_l(wchar_t *, const wchar_t *, size_t, locale_t);
#endif
int wmemcmp(const wchar_t *, const wchar_t *, size_t);
wchar_t *wcschr(const wchar_t *, wchar_t);
size_t wcscspn(const wchar_t *, const wchar_t *);
wchar_t *wcspbrk(const wchar_t *, const wchar_t *);
wchar_t *wcsrchr(const wchar_t *, wchar_t);
size_t wcsspn(const wchar_t *, const wchar_t *);
wchar_t *wcsstr(const wchar_t *, const wchar_t *);
wchar_t *wcstok(wchar_t * restrict, const wchar_t * restrict, wchar_t ** restrict);
wchar_t *wmemchr(const wchar_t *, wchar_t, size_t);
size_t wcslen(const wchar_t *);
wchar_t *wmemset(wchar_t *, wchar_t, size_t);
size_t wcsftime(wchar_t * restrict, size_t, const wchar_t * restrict, const struct tm * restrict);
wint_t btowc(int);
int wctob(wint_t);
int mbsinit(const mbstate_t *);
size_t mbrlen(const char * restrict, size_t, mbstate_t * restrict);
size_t mbrtowc(wchar_t * restrict, const char * restrict, size_t, mbstate_t * restrict);
size_t wcrtomb(char * restrict, wchar_t, mbstate_t * restrict);
size_t mbsrtowcs(wchar_t * restrict, const char ** restrict, size_t, mbstate_t * restrict);
size_t wcsrtombs(char * restrict, const wchar_t ** restrict, size_t, mbstate_t * restrict);

/* Parenthesized names access the actual library functions. */
#define wcschr(s, c) _Generic((s), const wchar_t *: (const wchar_t *)(wcschr)((s), (c)), default: (wcschr)((s), (c)))
#define wcspbrk(s, a) _Generic((s), const wchar_t *: (const wchar_t *)(wcspbrk)((s), (a)), default: (wcspbrk)((s), (a)))
#define wcsrchr(s, c) _Generic((s), const wchar_t *: (const wchar_t *)(wcsrchr)((s), (c)), default: (wcsrchr)((s), (c)))
#define wcsstr(s, a) _Generic((s), const wchar_t *: (const wchar_t *)(wcsstr)((s), (a)), default: (wcsstr)((s), (a)))
#define wmemchr(s, c, n) _Generic((s), const wchar_t *: (const wchar_t *)(wmemchr)((s), (c), (n)), default: (wmemchr)((s), (c), (n)))
#endif
