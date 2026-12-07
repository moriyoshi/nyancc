/* alloca (glibc <alloca.h>).  nyancc's alloca is a compiler built-in whose
   blocks are heap-backed and freed when the calling function returns,
   unwinds or is skipped by -funwind-longjmp (docs/IMPLEMENTATION_DEFINED.md,
   "alloca").  It exists in the GNU modes (-std=gnu23), where the macro below
   makes every call the built-in; in strict C23 there is no built-in and the
   declaration only names an ordinary external function. */
#ifndef __NYANCC_ALLOCA_H
#define __NYANCC_ALLOCA_H

#include <stddef.h>

extern void *alloca(size_t);
#ifndef __STRICT_ANSI__
#define alloca(size) __builtin_alloca(size)
#endif

#endif
