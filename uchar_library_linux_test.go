//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestUcharConversions(t *testing.T) {
	requireJITHost(t)
	const source = `
#include <errno.h>
#include <locale.h>
#include <stdlib.h>
#include <string.h>
#include <uchar.h>
int convert(void) {
    mbstate_t s = {0};
    char8_t c8 = 0;
    char16_t c16 = 0;
    char32_t c32 = 0;
    char out[8] = {0};
    if (mbrtoc8(&c8, "A", 1, &s) != 1 || c8 != u8'A') return 1;
    if (c8rtomb(out, c8, &s) != 1 || out[0] != 'A') return 2;
    if (mbrtoc16(&c16, "B", 1, &s) != 1 || c16 != u'B') return 3;
    if (c16rtomb(out, c16, &s) != 1 || out[0] != 'B') return 4;
    if (mbrtoc32(&c32, "C", 1, &s) != 1 || c32 != U'C') return 5;
    if (c32rtomb(out, c32, &s) != 1 || out[0] != 'C') return 6;
    if (mbrtoc32(&c32, "", 1, &s) != 0 || c32 != 0) return 7;
    return 0;
}

static int convert_multibyte(void) {
    const char input[] = "\xf0\x9f\x98\x80";
    mbstate_t state = {0};
    char8_t byte;
    char16_t pair;
    char32_t code;
    char out[4];
    if (mbrtoc8(&byte, input, 4, &state) != 4 || byte != 0xf0) return 1;
    for (int i = 1; i < 4; ++i) {
        if (mbrtoc8(&byte, "", 1, &state) != (size_t)-3 || byte != (unsigned char)input[i]) return 2;
    }
    for (int i = 0; i < 3; ++i) {
        if (c8rtomb(out, (unsigned char)input[i], &state) != 0) return 3;
    }
    if (c8rtomb(out, (unsigned char)input[3], &state) != 4 || memcmp(out, input, 4)) return 4;
    if (mbrtoc16(&pair, input, 4, &state) != 4 || pair != 0xd83d) return 5;
    if (mbrtoc16(&pair, "", 1, &state) != (size_t)-3 || pair != 0xde00) return 6;
    if (mbrtoc32(&code, input, 2, &state) != (size_t)-2) return 7;
    if (mbrtoc32(&code, input + 2, 2, &state) != 2 || code != 0x1f600) return 8;
    errno = 0;
    if (mbrtoc32(&code, "\xff", 1, &state) != (size_t)-1 || errno != EILSEQ) return 9;
    return 0;
}

int convert_utf8(void) {
    const char *old = setlocale(LC_CTYPE, NULL);
    char *saved = old ? strdup(old) : NULL;
    if (!saved) return 10;
    int result = setlocale(LC_CTYPE, "C.UTF-8") ? convert_multibyte() : 11;
    if (!setlocale(LC_CTYPE, saved)) result = 12;
    free(saved);
    return result;
}
`
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, tc.flavor)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "convert", 0)
			result, err := p.Call("convert_utf8")
			if err != nil {
				t.Fatal(err)
			}
			if result == 11 {
				t.Skip("C.UTF-8 locale unavailable")
			}
			if result != 0 {
				t.Fatalf("UTF-8 conversion failed at check %d", result)
			}
		})
	}
}
