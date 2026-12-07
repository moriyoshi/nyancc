//go:build linux && (amd64 || arm64)

package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestC23UcharFallback(t *testing.T) {
	const source = `
#include <errno.h>
#include <locale.h>
#include <stdlib.h>
#include <string.h>
#include <threads.h>
#include <uchar.h>
#include <wchar.h>
#define CHECK(x, n) if (!(x)) return n
static int worker(void *unused) {
    char out[16]; char8_t ch;
    (void)unused;
    if (c8rtomb(out, 'A', 0) != 1 || out[0] != 'A') return 1;
    if (mbrtoc8(&ch, "\xf0\x9f", 2, 0) != (size_t)-2) return 2;
    return 0;
}
static int check_conversion(void) {
    mbstate_t s = {0}, copy = {0};
    char8_t ch = 0; char out[16] = {0};
    const char *u = "\xf0\x9f\x98\x80";
    CHECK(setlocale(LC_CTYPE, "C.UTF-8") != 0, 90);
    CHECK(mbrtoc8(&ch, u, 2, &s) == (size_t)-2 && !mbsinit(&s), 1);
    copy = s;
    CHECK(mbrtoc8(&ch, u+2, 2, &s) == 2 && ch == 0xf0, 2);
    CHECK(mbrtoc8(&ch, 0, 0, &s) == (size_t)-3, 3);
    CHECK(mbrtoc8(&ch, "", 1, &s) == (size_t)-3 && ch == 0x98, 4);
    CHECK(mbrtoc8(&ch, "", 1, &s) == (size_t)-3 && ch == 0x80 && mbsinit(&s), 5);
    CHECK(mbrtoc8(&ch, u+2, 2, &copy) == 2 && ch == 0xf0, 6);
    s = copy;
    CHECK(mbrtoc8(&ch, "", 0, &s) == (size_t)-3 && ch == 0x9f, 7);
    CHECK(mbrtoc8(&ch, "", 0, &copy) == (size_t)-3 && ch == 0x9f, 8);
    s = (mbstate_t){0};
    CHECK(c8rtomb(out, 0xf0, &s) == 0 && !mbsinit(&s), 9);
    CHECK(c8rtomb(out, 0x9f, &s) == 0, 10);
    copy = s;
    CHECK(c8rtomb(out, 0x98, &s) == 0, 11);
    CHECK(c8rtomb(out, 0x80, &s) == 4 && !memcmp(out, u, 4) && mbsinit(&s), 12);
    CHECK(c8rtomb(out, 0x98, &copy) == 0, 13);
    CHECK(c8rtomb(out, 0x80, &copy) == 4 && !memcmp(out, u, 4), 14);
    errno = 0; CHECK(c8rtomb(out, 0xff, &s) == (size_t)-1 && errno == EILSEQ, 15);
    s = (mbstate_t){0}; errno = 0;
    CHECK(c8rtomb(out, 0xe0, &s) == 0 && c8rtomb(out, 0x80, &s) == (size_t)-1 && errno == EILSEQ, 16);
    s = (mbstate_t){0}; errno = 0;
    CHECK(mbrtoc8(&ch, "\xff", 1, &s) == (size_t)-1 && errno == EILSEQ, 17);
    s = (mbstate_t){0}; CHECK(c8rtomb(out, 0, &s) == 1 && !out[0], 18);
    CHECK(mbrtoc8(&ch, "", 1, &s) == 0 && !ch, 19);
    CHECK(mbrtoc8(&ch, "A", 1, 0) == 1 && ch == 'A', 20);
    CHECK(c8rtomb(out, 'A', 0) == 1 && out[0] == 'A', 21);
    CHECK(c8rtomb(0, 'Z', 0) == 1, 22);
    s = (mbstate_t){0};
    CHECK(mbrtoc8(&ch, "\xc2\xa2", 2, &s) == 2 && ch == 0xc2, 26);
    CHECK(mbrtoc8(&ch, "", 0, &s) == (size_t)-3 && ch == 0xa2, 27);
    CHECK(mbrtoc8(&ch, "\xe2\x82\xac", 3, &s) == 3 && ch == 0xe2, 28);
    CHECK(mbrtoc8(0, "", 0, &s) == (size_t)-3, 29);
    CHECK(mbrtoc8(&ch, "", 0, &s) == (size_t)-3 && ch == 0xac, 30);
    CHECK(c8rtomb(out, 0xe2, &s) == 0 && c8rtomb(out, 0x82, &s) == 0, 31);
    CHECK(c8rtomb(out, 0xac, &s) == 3 && !memcmp(out, "\xe2\x82\xac", 3), 32);
    CHECK(c8rtomb(out, 0xed, &s) == 0, 33);
    errno = 0; CHECK(c8rtomb(out, 0xa0, &s) == (size_t)-1 && errno == EILSEQ, 34);
    s = (mbstate_t){0}; CHECK(c8rtomb(out, 0xf4, &s) == 0, 35);
    errno = 0; CHECK(c8rtomb(out, 0x90, &s) == (size_t)-1 && errno == EILSEQ, 36);
    thrd_t thread; int thread_result = -1;
    CHECK(c8rtomb(out, 0xf0, 0) == 0, 37);
    CHECK(thrd_create(&thread, worker, 0) == thrd_success, 38);
    CHECK(thrd_join(thread, &thread_result) == thrd_success && !thread_result, 39);
    CHECK(c8rtomb(out, 0x9f, 0) == 0 && c8rtomb(out, 0x98, 0) == 0, 40);
    CHECK(c8rtomb(out, 0x80, 0) == 4 && !memcmp(out, u, 4), 41);
    CHECK(mbrtoc8(&ch, "A", 1, 0) == 1 && ch == 'A', 42);
    CHECK(setlocale(LC_CTYPE, "C") != 0, 23);
    s = (mbstate_t){0}; errno = 0;
    CHECK(c8rtomb(out, 0xc3, &s) == 0, 24);
    CHECK(c8rtomb(out, 0xa9, &s) == (size_t)-1 && errno == EILSEQ, 25);
    return 0;
}
int entry(void) {
    const char *old = setlocale(LC_CTYPE, 0);
    char *saved = old ? strdup(old) : 0;
    if (!saved) return 91;
    int result = check_conversion();
    if (!setlocale(LC_CTYPE, saved)) result = 92;
    free(saved);
    return result;
}
`
	for _, convention := range []abi.Flavor{abi.C, abi.Go} {
		units := []TranslationUnit{
			{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}},
			{Source: c23UcharImplementation, Options: SourceOptions{IncludeFS: StandardHeaders()}},
		}
		p, err := CompileProgram(units, compile.TargetSpec{}, convention)
		if err != nil {
			t.Fatal(err)
		}
		result, err := p.Call("entry")
		p.Close()
		if err != nil {
			t.Fatal(err)
		}
		if result == 90 {
			t.Skip("C.UTF-8 locale unavailable")
		}
		if result != 0 {
			t.Fatalf("conversion check %d failed", result)
		}
	}
}
