/* Shared character-field conversion for narrow and wide scanf. */
#include <errno.h>
#include <limits.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <wchar.h>

#ifndef ENOMEM
#define ENOMEM 12
#endif

typedef wint_t (*character_reader)(void *);

/* Return 1 for a complete field, 0 for a matching failure, and -1 for
   an input failure. Only a complete conversion writes the destination. */
static int scan_characters(void *input, character_reader read, size_t width,
                           int wide_input, int wide_output, void *dest) {
    char small[64];
    char *buffer = small;
    size_t capacity = sizeof(small), used = 0;
    int result = 1, invalid_encoding = 0, incomplete = 0;
    mbstate_t state = {};
    for (size_t i = 0; i < width; ++i) {
        wint_t c = read(input);
        if (c == WEOF) { result = i ? 0 : -1; break; }
        if (invalid_encoding) continue;

        wchar_t wide = (wchar_t)c;
        char byte = (char)c, bytes[MB_LEN_MAX];
        const void *data = &byte;
        size_t size = 1;
        if (wide_output) {
            if (!wide_input) {
                size_t n = mbrtowc(&wide, &byte, 1, &state);
                if (n == (size_t)-1) { invalid_encoding = 1; continue; }
                incomplete = n == (size_t)-2;
                if (incomplete) continue;
            }
            data = &wide;
            size = sizeof(wide);
        } else if (wide_input) {
            size = wcrtomb(bytes, wide, &state);
            if (size == (size_t)-1) { invalid_encoding = 1; continue; }
            data = bytes;
        }
        if (!dest) continue;

        if (size > SIZE_MAX - used) { errno = ENOMEM; result = -1; break; }
        if (used + size > capacity) {
            size_t next = used + size;
            if (capacity <= SIZE_MAX / 2 && 2 * capacity > next) next = 2 * capacity;
            char *grown;
            if (buffer == small) {
                grown = malloc(next);
                if (grown) memcpy(grown, small, used);
            } else {
                grown = realloc(buffer, next);
            }
            if (!grown) { result = -1; break; }
            buffer = grown;
            capacity = next;
        }
        memcpy(buffer + used, data, size);
        used += size;
    }
    if (result > 0 && !invalid_encoding && !incomplete && dest)
        memcpy(dest, buffer, used);
    if (buffer != small) free(buffer);
    if (result > 0 && (invalid_encoding || incomplete)) {
        errno = EILSEQ;
        return -1;
    }
    return result;
}
