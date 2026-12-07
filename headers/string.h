/* N3220 string handling for Linux LP64. */
#ifndef __NYANCC_STRING_H
#define __NYANCC_STRING_H

#define __STDC_VERSION_STRING_H__ 202311L
#include <__nyancc_features.h>
typedef __NYANCC_SIZE_TYPE__ size_t;
#define NULL ((void *)0)
void *memcpy(void * restrict, const void * restrict, size_t);
void *memccpy(void * restrict, const void * restrict, int, size_t);
void *memmove(void *, const void *, size_t);
char *strcpy(char * restrict, const char * restrict);
char *strncpy(char * restrict, const char * restrict, size_t);
char *strdup(const char *);
char *strndup(const char *, size_t);
char *strcat(char * restrict, const char * restrict);
char *strncat(char * restrict, const char * restrict, size_t);
int memcmp(const void *, const void *, size_t);
void *memchr(const void *, int, size_t);
int strcmp(const char *, const char *);
int strcoll(const char *, const char *);
int strncmp(const char *, const char *, size_t);
size_t strxfrm(char * restrict, const char * restrict, size_t);
char *strchr(const char *, int);
size_t strcspn(const char *, const char *);
char *strpbrk(const char *, const char *);
char *strrchr(const char *, int);
size_t strspn(const char *, const char *);
char *strstr(const char *, const char *);
char *strtok(char * restrict, const char * restrict);
void *memset(void *, int, size_t);
void *memset_explicit(void *, int, size_t);
char *strerror(int);
size_t strlen(const char *);

#ifdef __NYANCC_POSIX_1B
char *strtok_r(char * restrict, const char * restrict, char ** restrict);
#endif
#ifdef __NYANCC_POSIX
#include <__nyancc_locale_t.h>
size_t strnlen(const char *, size_t);
char *strsignal(int);
char *stpcpy(char * restrict, const char * restrict);
char *stpncpy(char * restrict, const char * restrict, size_t);
int strcoll_l(const char *, const char *, locale_t);
size_t strxfrm_l(char *, const char *, size_t, locale_t);
char *strerror_l(int, locale_t);
#endif
#ifdef __NYANCC_MISC
size_t strlcpy(char * restrict, const char * restrict, size_t);
size_t strlcat(char * restrict, const char * restrict, size_t);
void explicit_bzero(void *, size_t);
#endif
#ifdef __NYANCC_GNU
char *strchrnul(const char *, int);
void *memrchr(const void *, int, size_t);
/* The GNU form; the XSI form (int result) is not declared. */
char *strerror_r(int, char *, size_t);
#endif

/* Parenthesized names denote the actual C library functions. */
#define strchr(s, c) _Generic((s), const char *: (const char *)(strchr)((s), (c)), default: (strchr)((s), (c)))
#define strpbrk(s, a) _Generic((s), const char *: (const char *)(strpbrk)((s), (a)), default: (strpbrk)((s), (a)))
#define strrchr(s, c) _Generic((s), const char *: (const char *)(strrchr)((s), (c)), default: (strrchr)((s), (c)))
#define strstr(s, a) _Generic((s), const char *: (const char *)(strstr)((s), (a)), default: (strstr)((s), (a)))
#define memchr(s, c, n) _Generic(1 ? (s) : (void *)(char *)0, const void *: (const void *)(memchr)((s), (c), (n)), default: (memchr)((s), (c), (n)))
#endif
