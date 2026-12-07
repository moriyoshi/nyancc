/* Hosted 386 differential: time_t is 32 bits (glibc's i386 default ABI). */
#define _GNU_SOURCE 1
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <limits.h>

int main(void) {
	setenv("TZ", "UTC", 1);
	tzset();
	printf("sizes %zu %zu %zu %zu\n", sizeof(time_t), sizeof(clock_t), sizeof(struct tm), sizeof(struct timespec));
	time_t t = 1700000000;
	struct tm tm;
	gmtime_r(&t, &tm);
	printf("gmtime %04d-%02d-%02d %02d:%02d:%02d wday %d yday %d isdst %d\n", tm.tm_year + 1900, tm.tm_mon + 1, tm.tm_mday, tm.tm_hour, tm.tm_min, tm.tm_sec, tm.tm_wday, tm.tm_yday, tm.tm_isdst);
	char buf[128];
	size_t n = strftime(buf, sizeof buf, "%Y-%m-%d %H:%M:%S %a %b %j %U %p %Z %%", &tm);
	printf("strftime %zu [%s]\n", n, buf);
	n = strftime(buf, sizeof buf, "%A %B %e %y %I %M %w", &tm);
	printf("strftime2 %zu [%s]\n", n, buf);
	struct tm *lt = localtime(&t);
	printf("localtime %d %d %ld %s\n", lt->tm_hour, lt->tm_mday, (long)lt->tm_gmtoff, lt->tm_zone);
	struct tm m = { .tm_year = 100, .tm_mon = 1, .tm_mday = 29, .tm_hour = 12 };
	time_t mt = mktime(&m);
	printf("mktime %ld wday %d yday %d\n", (long)mt, m.tm_wday, m.tm_yday);
	printf("timegm %ld\n", (long)timegm(&m));
	printf("difftime %g\n", difftime(t + 90, t));
	printf("asctime %s", asctime(&tm));
	printf("ctime %s", ctime(&t));
	time_t last = INT_MAX;
	gmtime_r(&last, &tm);
	printf("y2038 %04d-%02d-%02d %02d:%02d:%02d\n", tm.tm_year + 1900, tm.tm_mon + 1, tm.tm_mday, tm.tm_hour, tm.tm_min, tm.tm_sec);
	time_t now = time(NULL);
	printf("now>2023 %d\n", now > 1700000000);
	struct timespec ts;
	{ int rc = clock_gettime(CLOCK_REALTIME, &ts); printf("clock_gettime %d %d\n", rc, ts.tv_sec > 1700000000); }
	printf("clock_getres %d\n", clock_getres(CLOCK_MONOTONIC, &ts));
	{ int rc = timespec_get(&ts, TIME_UTC); printf("timespec_get %d %d\n", rc, ts.tv_nsec >= 0 && ts.tv_nsec < 1000000000); }
	printf("clock %d\n", clock() >= 0);
	struct timespec req = { 0, 1000000 };
	printf("nanosleep %d\n", nanosleep(&req, NULL));
	return 0;
}
