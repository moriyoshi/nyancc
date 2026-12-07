package nyancc

import (
	"runtime"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func TestWcharHeaderTargets(t *testing.T) {
	const source = `
#include <wchar.h>
#include <wchar.h>
#include <stddef.h>
#include <stdio.h>
#include <time.h>
#include <uchar.h>
#include <wctype.h>
static_assert(__STDC_VERSION_WCHAR_H__ == 202311L);
static_assert(sizeof(wchar_t) == 4 && sizeof(mbstate_t) == 8);
static_assert(WCHAR_WIDTH == 32);
static_assert(WEOF == (wint_t)-1);
wchar_t mutable[4];
const wchar_t immutable[4];
static_assert(_Generic(wcschr(mutable, 0), wchar_t *: 1, default: 0));
static_assert(_Generic(wcschr(nullptr, 0), wchar_t *: 1, default: 0));
static_assert(_Generic(wcspbrk(mutable, immutable), wchar_t *: 1, default: 0));
static_assert(_Generic(wcsrchr(mutable, 0), wchar_t *: 1, default: 0));
static_assert(_Generic(wcsstr(mutable, immutable), wchar_t *: 1, default: 0));
static_assert(_Generic(wmemchr(mutable, 0, 4), wchar_t *: 1, default: 0));
static_assert(_Generic(wcschr(immutable, 0), const wchar_t *: 1, default: 0));
static_assert(_Generic(wcspbrk(immutable, mutable), const wchar_t *: 1, default: 0));
static_assert(_Generic(wcsrchr(immutable, 0), const wchar_t *: 1, default: 0));
static_assert(_Generic(wcsstr(immutable, mutable), const wchar_t *: 1, default: 0));
static_assert(_Generic(wmemchr(immutable, 0, 4), const wchar_t *: 1, default: 0));
static_assert(_Generic((wcschr)(immutable, 0), wchar_t *: 1, default: 0));
size_t wcsftime(wchar_t * restrict, size_t, const wchar_t * restrict, const struct tm * restrict);
wint_t fgetwc(FILE *);
`
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			tokens, err := frontend.PreprocessSourceForTarget(source, SourceOptions{IncludeFS: StandardHeaders()}, frontend.TargetFor(arch))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := frontend.ParseIntTranslationUnitForTarget(tokens, frontend.TargetFor(arch)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestWcharHeaderRuntime(t *testing.T) {
	requireJITHost(t)
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("automatic GNU libc binding requires amd64 or arm64")
	}
	const source = `
#include <wchar.h>
int entry(void) {
    wchar_t text[16]; wchar_t *end; mbstate_t state = {0};
    const char *src = "hello";
    if (mbsrtowcs(text, &src, 16, &state) != 5 || src != 0) return 1;
    if (wcslen(text) != 5 || wcschr(text, L'l') != text + 2) return 2;
    const wchar_t *p = text;
    if (wcschr(p++, L'e') != text + 1 || p != text + 1) return 5;
    p = text; if (wcspbrk(p++, L"el") != text + 1 || p != text + 1) return 6;
    p = text; if (wcsrchr(p++, L'l') != text + 3 || p != text + 1) return 7;
    p = text; if (wcsstr(p++, L"lo") != text + 3 || p != text + 1) return 8;
    p = text; if (wmemchr(p++, L'o', 5) != text + 4 || p != text + 1) return 9;
    if (wcstol(L"0b101010", &end, 0) != 42 || *end) return 3;
    int n = 0;
    if (swscanf(L"0b101010", L"%i", &n) != 1 || n != 42) return 4;
    return n;
}
`
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, tc.flavor)
			if err != nil {
				t.Fatal(err)
			}
			defer prog.Close()
			assertProgramResult(t, prog, "entry", 42)
		})
	}
}
