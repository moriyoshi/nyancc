//go:build linux && (amd64 || arm64)

package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestC23PrintfFallback(t *testing.T) {
	requireJITHost(t)
	const source = `
#include <errno.h>
#include <stdarg.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <wchar.h>
static int format(char *s, size_t n, const char *f, ...) {
    va_list ap; va_start(ap, f); int r = vsnprintf(s, n, f, ap); va_end(ap); return r;
}
static int wformat(wchar_t *s, size_t n, const wchar_t *f, ...) {
    va_list ap; va_start(ap, f); int r = vswprintf(s, n, f, ap); va_end(ap); return r;
}
int entry(void) {
    char s[128]; wchar_t w[128]; signed char count = -1;
    int n = format(s, sizeof s, "%+06w16d|%#w8b|%wf32u%w8n", 12, 5, 4294967297UL, &count);
    if (strcmp(s, "+00012|0b101|4294967297") || n != 23 || count != 23) return 1;
    if (snprintf(s, sizeof s, "%3$*1$.*2$w32d %% w32d", 6, 3, 12) != 13 || strcmp(s, "   012 % w32d")) return 2;
    count = -1;
    if (wformat(w, 128, L"%wf16u/%w8n%w32d", 4294967297UL, &count, 42) != 13 ||
        wcscmp(w, L"4294967297/42") || count != 11) return 3;
    errno = EDOM;
    if (format(s, sizeof s, "%m/%w32d", 42) < 0 || errno != EDOM || strncmp(s, strerror(EDOM), strlen(strerror(EDOM)))) return 4;
    if (snprintf(s, sizeof s, "%w128d", 42) >= 0) return 9;
    if (swprintf(w, 128, L"%wf128u", 42U) >= 0) return 10;
    FILE *f = tmpfile(); if (!f) return 5;
    if (fprintf(f, "%w64d", 42L) != 2 || fseek(f, 0, SEEK_SET) || fgetc(f) != '4' || fgetc(f) != '2') { fclose(f); return 6; }
    fclose(f);
    f = tmpfile(); if (!f) return 7;
    if (fwprintf(f, L"%w64d", 42L) != 2 || fseek(f, 0, SEEK_SET) || fgetwc(f) != L'4' || fgetwc(f) != L'2') { fclose(f); return 8; }
    fclose(f);
    return 0;
}
`
	units := []TranslationUnit{
		{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}},
		{Source: c23PrintfImplementation, Options: SourceOptions{IncludeFS: StandardHeaders()}},
	}
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		for _, input := range [][]TranslationUnit{units, units[:1]} {
			p, err := CompileProgram(input, compile.TargetSpec{}, flavor)
			if err != nil {
				t.Fatal(err)
			}
			assertProgramResult(t, p, "entry", 0)
			p.Close()
		}
	}
}
