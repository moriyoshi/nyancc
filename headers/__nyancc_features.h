/* Visibility of names that ISO C does not declare, decided as glibc's
   <features.h> does (docs/IMPLEMENTATION_DEFINED.md, "Feature test macros"):
   __NYANCC_GNU      _GNU_SOURCE.
   __NYANCC_MISC     _DEFAULT_SOURCE, or no feature macro in a mode that is not
                     strict (-std=gnu23: __STRICT_ANSI__ is undefined), or GNU.
   __NYANCC_POSIX_1B POSIX.1b: _POSIX_C_SOURCE >= 199309L, _XOPEN_SOURCE >= 500
                     or MISC (clocks, timers, nanosleep, threads-safe variants).
   __NYANCC_POSIX_2K POSIX.1-2001: _POSIX_C_SOURCE >= 200112L,
                     _XOPEN_SOURCE >= 600 or MISC.
   __NYANCC_POSIX    POSIX.1-2008: _POSIX_C_SOURCE >= 200809L,
                     _XOPEN_SOURCE >= 700 or MISC.
   As glibc, _XOPEN_SOURCE N implies the _POSIX_C_SOURCE of that edition (500:
   199506L, 600: 200112L, 700: 200809L). Strict C23 with no feature macro
   declares only the ISO names. */
#ifndef __NYANCC_FEATURES_H
#define __NYANCC_FEATURES_H

#if defined(_GNU_SOURCE)
#define __NYANCC_GNU 1
#endif
#if defined(__NYANCC_GNU) || defined(_DEFAULT_SOURCE) || \
    (!defined(__STRICT_ANSI__) && !defined(_POSIX_C_SOURCE) && !defined(_XOPEN_SOURCE))
#define __NYANCC_MISC 1
#endif
#if defined(__NYANCC_MISC)
#define __NYANCC_POSIX_LEVEL 200809L
#elif defined(_POSIX_C_SOURCE)
#define __NYANCC_POSIX_LEVEL _POSIX_C_SOURCE
#elif defined(_XOPEN_SOURCE) && _XOPEN_SOURCE >= 700
#define __NYANCC_POSIX_LEVEL 200809L
#elif defined(_XOPEN_SOURCE) && _XOPEN_SOURCE >= 600
#define __NYANCC_POSIX_LEVEL 200112L
#elif defined(_XOPEN_SOURCE) && _XOPEN_SOURCE >= 500
#define __NYANCC_POSIX_LEVEL 199506L
#else
#define __NYANCC_POSIX_LEVEL 0L
#endif
#if defined(_XOPEN_SOURCE) && defined(_POSIX_C_SOURCE) && _XOPEN_SOURCE >= 700 && _POSIX_C_SOURCE < 200809L
#undef __NYANCC_POSIX_LEVEL
#define __NYANCC_POSIX_LEVEL 200809L
#endif
#if __NYANCC_POSIX_LEVEL >= 199309L
#define __NYANCC_POSIX_1B 1
#endif
#if __NYANCC_POSIX_LEVEL >= 200112L
#define __NYANCC_POSIX_2K 1
#endif
#if __NYANCC_POSIX_LEVEL >= 200809L
#define __NYANCC_POSIX 1
#endif

#endif
