/* C23 time bases for C libraries whose timespec_get and timespec_getres
 * support only TIME_UTC.  The Linux clock IDs are CLOCK_REALTIME 0,
 * CLOCK_MONOTONIC 1, CLOCK_PROCESS_CPUTIME_ID 2 and CLOCK_THREAD_CPUTIME_ID 3,
 * which match the values of TIME_UTC - 1 through TIME_THREAD_ACTIVE - 1. */
#include <time.h>

int clock_gettime(int, struct timespec *);
int clock_getres(int, struct timespec *);

static int clock_of(int base) {
    if (base == TIME_UTC || base == TIME_MONOTONIC || base == TIME_ACTIVE || base == TIME_THREAD_ACTIVE)
        return base - 1;
    return -1;
}

int timespec_get(struct timespec *ts, int base) {
    int clock = clock_of(base);
    if (clock < 0 || !ts || clock_gettime(clock, ts) != 0)
        return 0;
    return base;
}

int timespec_getres(struct timespec *ts, int base) {
    int clock = clock_of(base);
    if (clock < 0)
        return 0;
    if (ts && clock_getres(clock, ts) != 0)
        return 0;
    return base;
}
