/* C thread interfaces for glibc on Linux amd64 and arm64. */
#ifndef __NYANCC_THREADS_H
#define __NYANCC_THREADS_H

#include <__nyancc_once.h>
#include <__nyancc_timespec.h>

typedef unsigned long thrd_t;
typedef int (*thrd_start_t)(void *);
typedef unsigned int tss_t;
typedef void (*tss_dtor_t)(void *);
#define TSS_DTOR_ITERATIONS 4

enum { thrd_success = 0, thrd_busy = 1, thrd_error = 2, thrd_nomem = 3, thrd_timedout = 4 };
enum { mtx_plain = 0, mtx_recursive = 1, mtx_timed = 2 };

#if defined(__NYANCC_LONG_DOUBLE_BINARY128__)
typedef union __nyancc_mtx_t { unsigned char __size[48]; long __align; } mtx_t;
#elif defined(__ILP32__)
typedef union __nyancc_mtx_t { unsigned char __size[24]; long __align; } mtx_t;
#else
typedef union __nyancc_mtx_t { unsigned char __size[40]; long __align; } mtx_t;
#endif
typedef union __nyancc_cnd_t { unsigned char __size[48]; long long __align; } cnd_t;

int cnd_broadcast(cnd_t *);
void cnd_destroy(cnd_t *);
int cnd_init(cnd_t *);
int cnd_signal(cnd_t *);
int cnd_timedwait(cnd_t * restrict, mtx_t * restrict, const struct timespec * restrict);
int cnd_wait(cnd_t *, mtx_t *);
void mtx_destroy(mtx_t *);
int mtx_init(mtx_t *, int);
int mtx_lock(mtx_t *);
int mtx_timedlock(mtx_t * restrict, const struct timespec * restrict);
int mtx_trylock(mtx_t *);
int mtx_unlock(mtx_t *);
int thrd_create(thrd_t *, thrd_start_t, void *);
thrd_t thrd_current(void);
int thrd_detach(thrd_t);
int thrd_equal(thrd_t, thrd_t);
[[noreturn]] void thrd_exit(int);
int thrd_join(thrd_t, int *);
int thrd_sleep(const struct timespec *, struct timespec *);
void thrd_yield(void);
int tss_create(tss_t *, tss_dtor_t);
void tss_delete(tss_t);
void *tss_get(tss_t);
int tss_set(tss_t, void *);
#endif
