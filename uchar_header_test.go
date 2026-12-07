package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"testing"
)

func TestUcharHeaderTargetABI(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			source := `
#include <stddef.h>
#include <stdint.h>
#include <uchar.h>
#include <uchar.h>
static_assert(__STDC_VERSION_UCHAR_H__ == 202311L);
static_assert(sizeof(mbstate_t) == 8 && alignof(mbstate_t) == 4);
static_assert(offsetof(mbstate_t, __value) == 4);
static_assert(_Generic((char8_t)0, unsigned char: 1, default: 0));
static_assert(_Generic((char16_t)0, uint_least16_t: 1, default: 0));
static_assert(_Generic((char32_t)0, uint_least32_t: 1, default: 0));
static_assert(_Generic(u8'a', char8_t: 1, default: 0));
static_assert(_Generic(u'a', char16_t: 1, default: 0));
static_assert(_Generic(U'a', char32_t: 1, default: 0));
static_assert(_Generic(&u8"a"[0], char8_t *: 1, default: 0));
static_assert(_Generic(&u"a"[0], char16_t *: 1, default: 0));
static_assert(_Generic(&U"a"[0], char32_t *: 1, default: 0));
size_t mbrtoc8(char8_t * restrict, const char * restrict, size_t, mbstate_t * restrict);
size_t c8rtomb(char * restrict, char8_t, mbstate_t * restrict);
size_t mbrtoc16(char16_t * restrict, const char * restrict, size_t, mbstate_t * restrict);
size_t c16rtomb(char * restrict, char16_t, mbstate_t * restrict);
size_t mbrtoc32(char32_t * restrict, const char * restrict, size_t, mbstate_t * restrict);
size_t c32rtomb(char * restrict, char32_t, mbstate_t * restrict);
mbstate_t state = {0};
`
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
