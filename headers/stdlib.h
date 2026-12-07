/* N3220 general utilities for Linux LP64. */
#ifndef __NYANCC_STDLIB_H
#define __NYANCC_STDLIB_H

#include <__nyancc_once.h>
#include <__nyancc_features.h>
#include <__nyancc_wchar.h>

typedef __NYANCC_SIZE_TYPE__ size_t;
typedef __nyancc_wchar_t wchar_t;
#define NULL ((void *)0)
#define __STDC_VERSION_STDLIB_H__ 202311L
#define EXIT_FAILURE 1
#define EXIT_SUCCESS 0
#define RAND_MAX 2147483647
#define MB_CUR_MAX (__ctype_get_mb_cur_max())

size_t __ctype_get_mb_cur_max(void);
double atof(const char *);
int atoi(const char *);
long atol(const char *);
long long atoll(const char *);
double strtod(const char * restrict, char ** restrict);
float strtof(const char * restrict, char ** restrict);
long double strtold(const char * restrict, char ** restrict);
int strfromd(char * restrict, size_t, const char * restrict, double);
int strfromf(char * restrict, size_t, const char * restrict, float);
int strfroml(char * restrict, size_t, const char * restrict, long double);
long strtol(const char * restrict, char ** restrict, int);
long long strtoll(const char * restrict, char ** restrict, int);
unsigned long strtoul(const char * restrict, char ** restrict, int);
unsigned long long strtoull(const char * restrict, char ** restrict, int);
int rand(void);
void srand(unsigned int);
void *aligned_alloc(size_t, size_t);
void *calloc(size_t, size_t);
void free(void *);
void free_sized(void *, size_t);
void free_aligned_sized(void *, size_t, size_t);
void *malloc(size_t);
void *realloc(void *, size_t);
[[noreturn]] void abort(void);
int atexit(void (*)(void));
int at_quick_exit(void (*)(void));
[[noreturn]] void exit(int);
[[noreturn]] void quick_exit(int);
[[noreturn]] void _Exit(int);
char *getenv(const char *);
int system(const char *);
void *bsearch(const void *, const void *, size_t, size_t, int (*)(const void *, const void *));
#define bsearch(key, base, nmemb, size, compare) \
    ((typeof(__nyancc_bsearch_result((base))))(bsearch)((key), (const void *)(base), (nmemb), (size), (compare)))
void qsort(void *, size_t, size_t, int (*)(const void *, const void *));
int abs(int);
long labs(long);
long long llabs(long long);
typedef struct { int quot, rem; } div_t;
typedef struct { long quot, rem; } ldiv_t;
typedef struct { long long quot, rem; } lldiv_t;
div_t div(int, int);
ldiv_t ldiv(long, long);
lldiv_t lldiv(long long, long long);

int mblen(const char *, size_t);
int mbtowc(wchar_t * restrict, const char * restrict, size_t);
int wctomb(char *, wchar_t);
size_t mbstowcs(wchar_t * restrict, const char * restrict, size_t);
size_t wcstombs(char * restrict, const wchar_t * restrict, size_t);
size_t memalignment(const void *);

#ifdef __NYANCC_POSIX_1B
int putenv(char *);
char *realpath(const char * restrict, char * restrict);
int mkstemp(char *);
int rand_r(unsigned int *);
long random(void);
void srandom(unsigned int);
char *initstate(unsigned int, char *, size_t);
char *setstate(char *);
double drand48(void);
double erand48(unsigned short[3]);
long lrand48(void);
long nrand48(unsigned short[3]);
long mrand48(void);
long jrand48(unsigned short[3]);
void srand48(long);
unsigned short *seed48(unsigned short[3]);
#endif
#ifdef __NYANCC_POSIX_2K
int setenv(const char *, const char *, int);
int unsetenv(const char *);
int posix_memalign(void **, size_t, size_t);
#endif
#ifdef __NYANCC_POSIX
char *mkdtemp(char *);
#endif
#ifdef __NYANCC_MISC
char *mktemp(char *);
#include <alloca.h>
#endif
#ifdef __NYANCC_GNU
#include <__nyancc_locale_t.h>
char *secure_getenv(const char *);
char *canonicalize_file_name(const char *);
double strtod_l(const char * restrict, char ** restrict, locale_t);
float strtof_l(const char * restrict, char ** restrict, locale_t);
long double strtold_l(const char * restrict, char ** restrict, locale_t);
long strtol_l(const char * restrict, char ** restrict, int, locale_t);
long long strtoll_l(const char * restrict, char ** restrict, int, locale_t);
unsigned long strtoul_l(const char * restrict, char ** restrict, int, locale_t);
unsigned long long strtoull_l(const char * restrict, char ** restrict, int, locale_t);
#endif
#endif
