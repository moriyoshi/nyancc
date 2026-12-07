//go:build linux && (amd64 || arm64)

package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestUpperBinaryInttypesFormats(t *testing.T) {
	requireJITHost(t)
	const source = `
#include <inttypes.h>
#include <stdio.h>
#include <string.h>
#include <wchar.h>
#define CHECK(T, F) do { \
 T value = (T)5; \
 if (snprintf(buf, sizeof buf, "%#" F, value) != 5 || strcmp(buf, "0B101")) return __LINE__; \
 if (swprintf(wbuf, 32, L"%#" F, value) != 5 || wcscmp(wbuf, L"0B101")) return __LINE__; \
} while (0)
int entry(void) {
 char buf[32]; wchar_t wbuf[32];
 CHECK(uint8_t, PRIB8); CHECK(uint16_t, PRIB16);
 CHECK(uint32_t, PRIB32); CHECK(uint64_t, PRIB64);
 CHECK(uint_least8_t, PRIBLEAST8); CHECK(uint_least16_t, PRIBLEAST16);
 CHECK(uint_least32_t, PRIBLEAST32); CHECK(uint_least64_t, PRIBLEAST64);
 CHECK(uint_fast8_t, PRIBFAST8); CHECK(uint_fast16_t, PRIBFAST16);
 CHECK(uint_fast32_t, PRIBFAST32); CHECK(uint_fast64_t, PRIBFAST64);
 CHECK(uintmax_t, PRIBMAX); CHECK(uintptr_t, PRIBPTR);
 uint_fast32_t big = 0x100000001UL;
 if (snprintf(buf, sizeof buf, "%" PRIBFAST32, big) != 33) return 1;
 return 0;
}
`
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, flavor)
		if err != nil {
			t.Fatal(err)
		}
		assertProgramResult(t, p, "entry", 0)
		p.Close()
	}
}
