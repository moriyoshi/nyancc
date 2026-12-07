/* C23 wide scanner entry points, backed by the shared va_list scanners. */
#include <stdarg.h>
#include <stdio.h>
#include <wchar.h>

int __nyancc_c23_vfwscanf(FILE *, const wchar_t *, va_list);
int __nyancc_c23_vswscanf(const wchar_t *, const wchar_t *, va_list);

int vfwscanf(FILE *restrict stream, const wchar_t *restrict format, va_list args) {
    return __nyancc_c23_vfwscanf(stream, format, args);
}
int vwscanf(const wchar_t *restrict format, va_list args) {
    return __nyancc_c23_vfwscanf(stdin, format, args);
}
int vswscanf(const wchar_t *restrict source, const wchar_t *restrict format, va_list args) {
    return __nyancc_c23_vswscanf(source, format, args);
}
int fwscanf(FILE *restrict stream, const wchar_t *restrict format, ...) {
    va_list args;
    va_start(args, format);
    int result = __nyancc_c23_vfwscanf(stream, format, args);
    va_end(args);
    return result;
}
int wscanf(const wchar_t *restrict format, ...) {
    va_list args;
    va_start(args, format);
    int result = __nyancc_c23_vfwscanf(stdin, format, args);
    va_end(args);
    return result;
}
int swscanf(const wchar_t *restrict source, const wchar_t *restrict format, ...) {
    va_list args;
    va_start(args, format);
    int result = __nyancc_c23_vswscanf(source, format, args);
    va_end(args);
    return result;
}
