/* Partial N3220 header; the types follow the target's data model. */
#ifndef __NYANCC_STDDEF_H
#define __NYANCC_STDDEF_H
#include <__nyancc_wchar.h>
#define __STDC_VERSION_STDDEF_H__ 202311L
typedef __NYANCC_SIZE_TYPE__ size_t;
typedef __NYANCC_PTRDIFF_TYPE__ ptrdiff_t;
typedef __nyancc_wchar_t wchar_t;
typedef typeof(nullptr) nullptr_t;
typedef struct { alignas(16) unsigned char __alignment; } max_align_t;
#define NULL ((void *)0)
#define offsetof(type, member) __nyancc_offsetof(type, member)
#define unreachable() ((void)(1 / 0))
#endif
