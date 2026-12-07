/* N3220 variable argument facilities for supported target ABIs. */
#ifndef __NYANCC_STDARG_H
#define __NYANCC_STDARG_H
#define __STDC_VERSION_STDARG_H__ 202311L
typedef __nyancc_va_list va_list;
/* glibc's <syslog.h> and <stdio.h> spell the type this way (GCC's name). */
typedef __nyancc_va_list __gnuc_va_list;
#define va_start(ap, ...) __nyancc_va_start(ap)
#define va_arg(ap, type) __nyancc_va_arg(ap, type)
#define va_copy(dest, src) __nyancc_va_copy(dest, src)
#define va_end(ap) __nyancc_va_end(ap)
#endif
