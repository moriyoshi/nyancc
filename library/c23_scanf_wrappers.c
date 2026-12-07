/* C23 narrow scanner entry points, backed by the shared va_list scanners. */
#include <stdarg.h>
#include <stdio.h>

int __nyancc_c23_vfscanf(FILE *, const char *, va_list);
int __nyancc_c23_vsscanf(const char *, const char *, va_list);

int vfscanf(FILE *restrict stream, const char *restrict format, va_list args) {
    return __nyancc_c23_vfscanf(stream, format, args);
}
int vscanf(const char *restrict format, va_list args) {
    return __nyancc_c23_vfscanf(stdin, format, args);
}
int vsscanf(const char *restrict source, const char *restrict format, va_list args) {
    return __nyancc_c23_vsscanf(source, format, args);
}
int fscanf(FILE *restrict stream, const char *restrict format, ...) {
    va_list args;
    va_start(args, format);
    int result = __nyancc_c23_vfscanf(stream, format, args);
    va_end(args);
    return result;
}
int scanf(const char *restrict format, ...) {
    va_list args;
    va_start(args, format);
    int result = __nyancc_c23_vfscanf(stdin, format, args);
    va_end(args);
    return result;
}
int sscanf(const char *restrict source, const char *restrict format, ...) {
    va_list args;
    va_start(args, format);
    int result = __nyancc_c23_vsscanf(source, format, args);
    va_end(args);
    return result;
}
