package nyancc

import "testing"

// C23 generic string search functions keep the qualifiers of their first
// argument (7.26.5); memccpy, strndup, memset_explicit and strtok follow 7.26.
func TestAuditR5StringFunctions(t *testing.T) {
	audit7Run(t, false, `#include <string.h>
#include <stdlib.h>
#define CHECK(n, x) if (!(x)) return n
char *mutable_search(char *s) { return strchr(s, 'l'); }
int f(void) {
  char buf[32]; char rw[] = "hello"; const char cs[] = "hello";
  _Static_assert(_Generic(strchr(cs, 'l'), const char *: 1, default: 0));
  _Static_assert(_Generic(strchr(rw, 'l'), char *: 1, default: 0));
  _Static_assert(_Generic(strrchr(cs, 'l'), const char *: 1, default: 0));
  _Static_assert(_Generic(strpbrk(rw, "l"), char *: 1, default: 0));
  _Static_assert(_Generic(strstr(cs, "l"), const char *: 1, default: 0));
  _Static_assert(_Generic(memchr(cs, 'l', 5), const void *: 1, default: 0));
  _Static_assert(_Generic(memchr(rw, 'l', 5), void *: 1, default: 0));
  _Static_assert(_Generic((strchr)(cs, 'l'), char *: 1, default: 0));
  CHECK(1, memccpy(buf, "hello world", 'o', 32) == buf + 5);
  CHECK(2, memccpy(buf, "abc", 'z', 4) == NULL);
  CHECK(3, memccpy(buf, "abc", 'a' + 256, 4) == buf + 1);
  CHECK(4, memccpy(buf, "xyz", 'x', 0) == NULL);
  char *d = strndup("abcdef", 3); CHECK(5, d && !strcmp(d, "abc")); free(d);
  d = strndup("ab", 10); CHECK(6, d && !strcmp(d, "ab")); free(d);
  d = strdup("xyz"); CHECK(7, d && !strcmp(d, "xyz")); free(d);
  char s[8] = "abc"; CHECK(8, memset_explicit(s, 'q', 4) == s && s[0] == 'q' && s[3] == 'q');
  char t[] = "a,b;;c d"; int n = 0;
  for (char *p = strtok(t, ",; "); p; p = strtok(0, ",; ")) n += *p;
  CHECK(9, n == 'a' + 'b' + 'c' + 'd');
  char x[10]; CHECK(10, strxfrm(x, "abc", 10) == 3 && !strcmp(x, "abc") && strxfrm(0, "abcd", 0) == 4);
  CHECK(11, strcoll("a", "b") < 0 && strcoll("b", "a") > 0 && strcoll("a", "a") == 0);
  CHECK(12, strchr("abc", 0) != NULL && strrchr("abcb", 'b') != NULL);
  return 0;
}
`, 0)
}

// printf and scanf accept the C23 %b, %B and %wN/%wfN conversions (7.23.6.1,
// 7.23.6.2), snprintf truncates and returns the untruncated length, and the
// strto* functions accept a 0b prefix (7.24.1.7).
func TestAuditR5PrintfScanfC23(t *testing.T) {
	skipOnILP32Host(t)
	audit7Run(t, false, `#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include <inttypes.h>
#include <wchar.h>
#define CHECK(n, x) if (!(x)) return n
int f(void) {
  char b[100]; int a, c; short sh; signed char sc; long long ll;
  snprintf(b, sizeof b, "%b|%B|%#b|%#B|%08b|%-8b|%.8b", 10u, 10u, 10u, 10u, 10u, 10u, 10u);
  CHECK(1, !strcmp(b, "1010|1010|0b1010|0B1010|00001010|1010    |00001010"));
  snprintf(b, sizeof b, "%#b %#b %hhb %lb", 0u, 5u, 257u, 5ul); CHECK(2, !strcmp(b, "0 0b101 1 101"));
  snprintf(b, sizeof b, "%w8d %w16d %w32d %w64d", 300, 70000, -5, -6LL); CHECK(3, !strcmp(b, "44 4464 -5 -6"));
  snprintf(b, sizeof b, "%wf8u %wf16d %wf32d %wf64d", 300, 70000L, -5L, -6LL); CHECK(4, !strcmp(b, "44 70000 -5 -6"));
  snprintf(b, sizeof b, "%" PRIb8 " %" PRIB16 " %" PRIbLEAST32 " %" PRIbFAST64 " %" PRIbMAX " %" PRIbPTR,
           (uint8_t)5, (uint16_t)6, (uint32_t)7, (uint64_t)8, (uintmax_t)9, (uintptr_t)10);
  CHECK(5, !strcmp(b, "101 110 111 1000 1001 1010"));
  CHECK(6, snprintf(b, 5, "%d-%s", 12345, "abcdef") == 12 && !strcmp(b, "1234"));
  CHECK(7, snprintf(b, 0, "%d", 123456) == 6 && snprintf(NULL, 0, "%.3f", 3.14159) == 5);
  b[0] = 'x'; CHECK(8, snprintf(b, 1, "x") == 1 && b[0] == 0);
  wchar_t w[40]; CHECK(9, swprintf(w, 40, L"%b %w16d", 5u, 70000) == 8 && !wcscmp(w, L"101 4464"));
  CHECK(10, sscanf("101 0b11 0x1f 077", "%b %i %i %i", &a, &c, &sh, &sc) == 4 && a == 5 && c == 3 && sh == 31 && sc == 63);
  CHECK(11, sscanf("300 70000 -5", "%w8d %w16d %w32d", &sc, &sh, &a) == 3 && sc == 44 && sh == 4464 && a == -5);
  CHECK(12, sscanf("300 70000 99999999999", "%wf8u %wf16u %wf64d", &sc, &sh, &ll) == 3 && ll == 99999999999LL);
  CHECK(13, sscanf("0b101 0B1", "%b %b", &a, &c) == 2 && a == 5 && c == 1);
  a = -1; CHECK(14, sscanf("0b2", "%i", &a) == 0 && sscanf("0b", "%b", &a) == 0 && a == -1);
  char *e; CHECK(15, strtol("0b101", &e, 0) == 5 && *e == 0 && strtol("0B11", &e, 2) == 3 && *e == 0);
  CHECK(16, strtol("0b", &e, 0) == 0 && *e == 'b' && strtoull("-0b1", &e, 0) == (unsigned long long)-1);
  CHECK(17, strtoimax("0b110", &e, 0) == 6 && strtoumax("0B11", &e, 2) == 3);
  wchar_t *we; CHECK(18, wcstol(L"0b11", &we, 0) == 3 && wcstoimax(L"-0b11", &we, 0) == -3 && wcstoull(L"0b1", &we, 2) == 1);
  CHECK(19, swscanf(L"101 300", L"%b %w8d", &a, &sc) == 2 && a == 5 && sc == 44);
  return 0;
}
`, 0)
}

// timespec_get, timespec_getres, gmtime_r, localtime_r and strftime
// conversions behave as 7.29 requires; gmtime results are zone independent.
func TestAuditR5TimeFunctions(t *testing.T) {
	audit7Run(t, false, `#include <time.h>
#include <string.h>
#define CHECK(n, x) if (!(x)) return n
int f(void) {
  struct timespec ts;
  CHECK(1, timespec_get(&ts, TIME_UTC) == TIME_UTC && ts.tv_sec > 1700000000 && ts.tv_nsec >= 0 && ts.tv_nsec < 1000000000L);
  CHECK(2, timespec_get(&ts, 0) == 0 && timespec_get(&ts, 12345) == 0);
  CHECK(3, timespec_getres(&ts, TIME_UTC) == TIME_UTC && (ts.tv_sec > 0 || ts.tv_nsec > 0) && timespec_getres(&ts, 99) == 0);
  time_t t = 1700000000; struct tm tm, tm2;
  CHECK(4, gmtime_r(&t, &tm) == &tm && tm.tm_year == 123 && tm.tm_mon == 10 && tm.tm_mday == 14 && tm.tm_hour == 22 && tm.tm_min == 13 &&
           tm.tm_sec == 20 && tm.tm_wday == 2 && tm.tm_yday == 317 && tm.tm_isdst == 0);
  CHECK(5, localtime_r(&t, &tm2) == &tm2);
  char b[200];
  CHECK(6, strftime(b, sizeof b, "%F %T %j %U %W %V %G %g %u %w %a %A %b %B %h %C %y %e %D %R %n%t%%", &tm) ==
           strlen("2023-11-14 22:13:20 318 46 46 46 2023 23 2 2 Tue Tuesday Nov November Nov 20 23 14 11/14/23 22:13 \n\t%") &&
           !strcmp(b, "2023-11-14 22:13:20 318 46 46 46 2023 23 2 2 Tue Tuesday Nov November Nov 20 23 14 11/14/23 22:13 \n\t%"));
  CHECK(7, strftime(b, sizeof b, "%I %p %r %H %M %S", &tm) == 26 && !strcmp(b, "10 PM 10:13:20 PM 22 13 20"));
  struct tm w = { .tm_year = 108, .tm_mon = 11, .tm_mday = 29 }; /* 2008-12-29 is in ISO week 1 of 2009 */
  mktime(&w);
  CHECK(8, strftime(b, sizeof b, "%G-W%V-%u", &w) == 10 && !strcmp(b, "2009-W01-1"));
  CHECK(9, strftime(b, 5, "%Y", &tm) == 4 && strftime(b, 4, "%Y", &tm) == 0 && strftime(b, 8, "", &tm) == 0);
  struct tm m = { .tm_year = 100, .tm_mday = 31 + 29 + 1, .tm_hour = 25, .tm_min = -1, .tm_sec = 61, .tm_isdst = -1 };
  mktime(&m);
  CHECK(10, m.tm_mon == 2 && m.tm_mday == 2 && m.tm_hour == 1 && m.tm_min == 0 && m.tm_sec == 1 && m.tm_wday == 4 && m.tm_yday == 61);
  struct tm z = { .tm_year = 100, .tm_mday = 1 };
  CHECK(11, timegm(&z) == 946684800 && z.tm_wday == 6);
  CHECK(12, difftime(10, 4) == 6.0 && difftime(0, -3) == 3.0);
  return 0;
}
`, 0)
}

// Unicode conversions (7.30): UTF-8, UTF-16 and UTF-32 with the multibyte
// encoding of the "C" locale replaced by the encoding glibc selects.
func TestAuditR5UnicodeConversions(t *testing.T) {
	audit7Run(t, false, `#include <uchar.h>
#include <wchar.h>
#include <errno.h>
#include <locale.h>
#include <string.h>
#define CHECK(n, x) if (!(x)) return n
int f(void) {
  if (!setlocale(LC_ALL, "C.UTF-8")) return 100;
  mbstate_t s = {0}; char8_t c8; char16_t c16; char32_t c32; char b[16];
  const char *u = "\xe3\x81\x82";
  CHECK(1, mbrtoc8(&c8, u, 1, &s) == (size_t)-2 && mbrtoc8(&c8, u + 1, 1, &s) == (size_t)-2 && mbrtoc8(&c8, u + 2, 1, &s) == 1 && c8 == 0xe3);
  CHECK(2, mbrtoc8(&c8, "", 1, &s) == (size_t)-3 || mbrtoc8(&c8, "", 1, &s) == 1);
  s = (mbstate_t){0};
  CHECK(3, c8rtomb(b, 0xe3, &s) == 0 && c8rtomb(b, 0x81, &s) == 0 && c8rtomb(b, 0x82, &s) == 3 && !memcmp(b, u, 3));
  s = (mbstate_t){0}; errno = 0;
  CHECK(4, c8rtomb(b, 0xe3, &s) == 0 && c8rtomb(b, 0x20, &s) == (size_t)-1 && errno == EILSEQ);
  s = (mbstate_t){0};
  CHECK(5, mbrtoc16(&c16, "\xf0\x9f\x98\x80", 4, &s) == 4 && c16 == 0xd83d && mbrtoc16(&c16, "", 1, &s) == (size_t)-3 && c16 == 0xde00);
  s = (mbstate_t){0};
  CHECK(6, c16rtomb(b, 0xd83d, &s) == 0 && c16rtomb(b, 0xde00, &s) == 4 && !memcmp(b, "\xf0\x9f\x98\x80", 4));
  s = (mbstate_t){0}; errno = 0;
  CHECK(7, c16rtomb(b, 0xde00, &s) == (size_t)-1 && errno == EILSEQ);
  s = (mbstate_t){0};
  CHECK(8, mbrtoc32(&c32, "\xf0\x9f", 2, &s) == (size_t)-2 && mbrtoc32(&c32, "\x98\x80", 2, &s) == 2 && c32 == 0x1f600);
  CHECK(9, c32rtomb(b, 0x1f600, &s) == 4 && c32rtomb(b, 0xd800, &s) == (size_t)-1);
  s = (mbstate_t){0}; wchar_t w;
  CHECK(10, mbrtowc(&w, "\xe3\x81", 2, &s) == (size_t)-2 && !mbsinit(&s) && mbrtowc(&w, "\x82", 1, &s) == 1 && w == 0x3042 && mbsinit(&s));
  CHECK(11, mbrtowc(&w, "", 1, &s) == 0 && w == 0 && mbsinit(&s));
  CHECK(12, wcrtomb(b, 0x3042, &s) == 3 && wcrtomb(NULL, L'a', &s) == 1);
  return 0;
}
`, 0)
}

// Type-generic math (7.27): generic selection per argument type including
// complex and integer arguments, and the C23 narrowing macros.
func TestAuditR5TgmathSelection(t *testing.T) {
	skipOnILP32Host(t)
	audit7Run(t, false, `#include <tgmath.h>
#define K(x) _Generic((x), float: 1, double: 2, long double: 3, float _Complex: 4, double _Complex: 5, long double _Complex: 6, int: 7, long: 8, default: 0)
int f(void) {
  float f = 0.5f; double d = 0.25; long double l = 0.75L; int i = 1; float _Complex cf = 0.5f; double _Complex cd = 0.5; long double _Complex cl = 0.5L;
  _Static_assert(K(sin(f)) == 1 && K(sin(d)) == 2 && K(sin(l)) == 3 && K(sin(i)) == 2 && K(sin(cf)) == 4 && K(sin(cd)) == 5 && K(sin(cl)) == 6);
  _Static_assert(K(fabs(cf)) == 1 && K(fabs(cd)) == 2 && K(fabs(cl)) == 3 && K(fabs(i)) == 2);
  _Static_assert(K(pow(f, i)) == 2 && K(pow(f, f)) == 1 && K(pow(f, l)) == 3 && K(pow(cf, f)) == 4 && K(pow(f, cd)) == 5 && K(pow(i, cl)) == 6);
  _Static_assert(K(creal(cf)) == 1 && K(creal(d)) == 2 && K(cimag(l)) == 3 && K(conj(i)) == 5 && K(conj(f)) == 4 && K(carg(cl)) == 3);
  _Static_assert(K(fmax(f, i)) == 2 && K(fmax(f, f)) == 1 && K(fma(f, f, l)) == 3 && K(scalbn(f, 2)) == 1 && K(ldexp(i, 2)) == 2);
  _Static_assert(K(ilogb(f)) == 7 && K(lround(f)) == 8 && K(lrint(l)) == 8 && K(llround(d)) == 0);
  _Static_assert(K(fadd(d, d)) == 1 && K(fadd(f, f)) == 1 && K(fadd(l, f)) == 1 && K(dadd(f, f)) == 2 && K(dadd(l, d)) == 2);
  _Static_assert(K(fsqrt(d)) == 1 && K(dsqrt(l)) == 2 && K(ffma(d, d, d)) == 1 && K(dfma(f, f, f)) == 2);
  _Static_assert(K(roundeven(f)) == 1 && K(nextup(l)) == 3 && K(fmaximum_num(i, f)) == 2 && K(rsqrt(i)) == 2 && K(exp10(f)) == 1);
  _Static_assert(K(pown(f, 2)) == 1 && K(rootn(l, 3)) == 3 && K(compoundn(d, 2)) == 2 && K(powr(f, d)) == 2);
  int ok = fadd(0.1, 0.2) == 0.3f && dadd(0.1L, 0.2L) == (double)(0.1L + 0.2L) && fabs(-1) == 1.0 && sqrt(4) == 2.0 && cabs(3.0 + 4.0 * I) == 5.0;
  return ok ? 0 : 1;
}
`, 0)
}

// TIME_MONOTONIC is a required macro of <time.h> (7.29.1p2); the optional
// time bases are supported by timespec_get and timespec_getres whether or not
// the host C library knows them (N3220 7.29.2.6, 7.29.2.7).
func TestAuditR5TimeBases(t *testing.T) {
	skipOnILP32Host(t)
	audit7Run(t, false, `#include <time.h>
#define CHECK(n, x) if (!(x)) return n
#if !defined(TIME_UTC) || !defined(TIME_MONOTONIC) || TIME_MONOTONIC <= 0 || TIME_MONOTONIC == TIME_UTC
#error time bases
#endif
int f(void) {
  struct timespec a, b, r;
  CHECK(1, TIME_UTC > 0 && TIME_ACTIVE != TIME_UTC && TIME_ACTIVE != TIME_MONOTONIC && TIME_THREAD_ACTIVE != TIME_ACTIVE &&
           TIME_THREAD_ACTIVE != TIME_UTC && TIME_THREAD_ACTIVE != TIME_MONOTONIC);
  CHECK(2, timespec_get(&a, TIME_MONOTONIC) == TIME_MONOTONIC && timespec_get(&b, TIME_MONOTONIC) == TIME_MONOTONIC);
  CHECK(3, b.tv_sec > a.tv_sec || (b.tv_sec == a.tv_sec && b.tv_nsec >= a.tv_nsec));
  CHECK(4, timespec_get(&a, TIME_ACTIVE) == TIME_ACTIVE && timespec_get(&a, TIME_THREAD_ACTIVE) == TIME_THREAD_ACTIVE);
  CHECK(5, timespec_get(&a, TIME_UTC) == TIME_UTC && a.tv_sec > 1700000000);
  CHECK(6, timespec_get(&a, 0) == 0 && timespec_get(&a, 5) == 0 && timespec_get(&a, -1) == 0);
  CHECK(7, timespec_getres(&r, TIME_MONOTONIC) == TIME_MONOTONIC && (r.tv_sec > 0 || r.tv_nsec > 0));
  CHECK(8, timespec_getres(&r, TIME_ACTIVE) == TIME_ACTIVE && timespec_getres(&r, TIME_THREAD_ACTIVE) == TIME_THREAD_ACTIVE);
  CHECK(9, timespec_getres(&r, 0) == 0 && timespec_getres(0, TIME_UTC) == TIME_UTC);
  return 0;
}
`, 0)
}
