/* locale_t, shared by <locale.h>, <string.h>, <ctype.h>, <wctype.h>, <wchar.h>
   and <stdlib.h>. The structure stays incomplete here; glibc's own headers
   complete it with the same typedef. */
#ifndef __NYANCC_LOCALE_T_H
#define __NYANCC_LOCALE_T_H

typedef struct __locale_struct *__locale_t;
typedef __locale_t locale_t;

#endif
