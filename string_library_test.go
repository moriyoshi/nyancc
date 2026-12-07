package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestStringLibrary(t *testing.T) {
	requireJITHost(t)
	const source = `
#include <string.h>
static_assert(__STDC_VERSION_STRING_H__ == 202311L);
typedef struct { int x; } item;
static_assert(_Generic(memchr((const item *)0, 0, 0), const void *: 1, default: 0));
static_assert(_Generic(memchr((const int (*)[2])0, 0, 0), const void *: 1, default: 0));
static_assert(_Generic(memchr((int (*)[2])0, 0, 0), void *: 1, default: 0));
static_assert(_Generic(memchr((item *)0, 0, 0), void *: 1, default: 0));
static_assert(_Generic(memchr(0, 0, 0), void *: 1, default: 0));
static_assert(_Generic(memchr(nullptr, 0, 0), void *: 1, default: 0));
static_assert(_Generic(strchr(nullptr, 0), char *: 1, default: 0));
static_assert(_Generic(strchr((const char *)0, 0), const char *: 1, default: 0));
static_assert(_Generic(strchr((char *)0, 0), char *: 1, default: 0));
static_assert(_Generic(strpbrk((const char *)0, ""), const char *: 1, default: 0));
static_assert(_Generic(strpbrk((char *)0, ""), char *: 1, default: 0));
static_assert(_Generic(strrchr((const char *)0, 0), const char *: 1, default: 0));
static_assert(_Generic(strrchr((char *)0, 0), char *: 1, default: 0));
static_assert(_Generic(strstr((const char *)0, ""), const char *: 1, default: 0));
static_assert(_Generic(strstr((char *)0, ""), char *: 1, default: 0));
static_assert(_Generic((strchr)((const char *)0, 0), char *: 1, default: 0));
int entry(void) {
    char text[] = "abcab"; const char *p = text; int c = 'b';
    if (strchr(p++, c++) != text+1 || p != text+1 || c != 'c') return 1;
    p = text; if (strpbrk(p++, "b") != text+1 || p != text+1) return 2;
    p = text; if (strrchr(p++, 'b') != text+4 || p != text+1) return 3;
    p = text; if (strstr(p++, "ca") != text+2 || p != text+1) return 4;
    p = text; if (memchr(p++, 'c', 5) != text+2 || p != text+1) return 5;
    char out[6] = {0};
    if (memccpy(out, text, 'c', 5) != out+3 || out[2] != 'c' || out[3]) return 6;
    if (memccpy(out, text, 'z', 2) != 0) return 7;
    void *(*clear)(void *, int, size_t) = memset_explicit;
    if (clear(out, 0x1ff, 3) != out || (unsigned char)out[0] != 255 ||
        (unsigned char)out[2] != 255 || out[3] != 0) return 8;
    if (clear(out, 0, 0) != out || (unsigned char)out[0] != 255) return 9;
    return 42;
}
`
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, flavor)
		if err != nil {
			t.Fatal(err)
		}
		assertProgramResult(t, p, "entry", 42)
		p.Close()
	}
}
