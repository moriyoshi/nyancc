/* N3220 date and time interfaces for GNU libc on Linux LP64. */
#ifndef __NYANCC_TIME_H
#define __NYANCC_TIME_H

#include <__nyancc_features.h>

#define __STDC_VERSION_TIME_H__ 202311L
#define NULL ((void *)0)
#define CLOCKS_PER_SEC ((clock_t)1000000)
#define TIME_UTC 1
#define TIME_MONOTONIC 2
#define TIME_ACTIVE 3
#define TIME_THREAD_ACTIVE 4

typedef __NYANCC_SIZE_TYPE__ size_t;
typedef long clock_t;
typedef long time_t;
#include <__nyancc_timespec.h>
/* glibc's guards for the types declared here, so that its own <time.h>,
   <sys/types.h> and <signal.h> do not declare them again. */
#define __clock_t_defined 1
#define __time_t_defined 1
#define __struct_tm_defined 1

struct tm {
    int tm_sec;
    int tm_min;
    int tm_hour;
    int tm_mday;
    int tm_mon;
    int tm_year;
    int tm_wday;
    int tm_yday;
    int tm_isdst;
    /* glibc spells these __tm_gmtoff and __tm_zone unless _DEFAULT_SOURCE is
       on. nyancc uses the names of the default mode in every mode: the member
       names decide whether a program's struct tm is compatible with the
       declarations the C library is bound with (hosted_library.go), and that
       check cannot depend on the feature test macros of one program. */
    long tm_gmtoff;
    const char *tm_zone;
};

clock_t clock(void);
double difftime(time_t, time_t);
time_t mktime(struct tm *);
time_t timegm(struct tm *);
time_t time(time_t *);
int timespec_get(struct timespec *, int);
int timespec_getres(struct timespec *, int);
[[deprecated]] char *asctime(const struct tm *);
[[deprecated]] char *ctime(const time_t *);
struct tm *gmtime(const time_t *);
struct tm *gmtime_r(const time_t *, struct tm *);
struct tm *localtime(const time_t *);
struct tm *localtime_r(const time_t *, struct tm *);
size_t strftime(char * restrict, size_t, const char * restrict, const struct tm * restrict);

#ifdef __NYANCC_POSIX_1B
/* POSIX.1b clocks and timers (Linux values, as glibc). */
typedef int clockid_t;
typedef void *timer_t;
#define __clockid_t_defined 1
#define __timer_t_defined 1
struct itimerspec { struct timespec it_interval; struct timespec it_value; };
#define __itimerspec_defined 1
#define CLOCK_REALTIME 0
#define CLOCK_MONOTONIC 1
#define CLOCK_PROCESS_CPUTIME_ID 2
#define CLOCK_THREAD_CPUTIME_ID 3
#define CLOCK_MONOTONIC_RAW 4
#define CLOCK_REALTIME_COARSE 5
#define CLOCK_MONOTONIC_COARSE 6
#define CLOCK_BOOTTIME 7
#define CLOCK_REALTIME_ALARM 8
#define CLOCK_BOOTTIME_ALARM 9
#define CLOCK_TAI 11
#define TIMER_ABSTIME 1
int nanosleep(const struct timespec *, struct timespec *);
int clock_getres(clockid_t, struct timespec *);
int clock_gettime(clockid_t, struct timespec *);
int clock_settime(clockid_t, const struct timespec *);
int timer_delete(timer_t);
int timer_settime(timer_t, int, const struct itimerspec * restrict, struct itimerspec * restrict);
int timer_gettime(timer_t, struct itimerspec *);
int timer_getoverrun(timer_t);
char *asctime_r(const struct tm * restrict, char * restrict);
char *ctime_r(const time_t * restrict, char * restrict);
char *strptime(const char * restrict, const char * restrict, struct tm * restrict);
void tzset(void);
extern char *tzname[2];
extern int daylight;
extern long timezone;
#endif
#ifdef __NYANCC_POSIX_2K
int clock_nanosleep(clockid_t, int, const struct timespec *, struct timespec *);
#endif

#endif
