//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestHostedTime(t *testing.T) {
	skipOnILP32Host(t)
	const source = `
#include <wchar.h>
#include <time.h>
#include <stddef.h>
#include <string.h>

static_assert(__STDC_VERSION_TIME_H__ == 202311L);
static_assert(sizeof(struct timespec) == 16 && offsetof(struct timespec, tv_nsec) == 8);
static_assert(sizeof(struct tm) == 56 && alignof(struct tm) == 8);
static_assert(_Generic(CLOCKS_PER_SEC, clock_t: 1, default: 0));

int entry(void) {
    time_t epoch = 0;
    struct tm utc, local;
    if (gmtime_r(&epoch, &utc) != &utc || utc.tm_year != 70 || utc.tm_yday != 0) return 1;
    if (localtime_r(&epoch, &local) != &local || mktime(&local) != epoch) return 2;
    char date[11];
    if (strftime(date, sizeof(date), "%Y-%m-%d", &utc) != 10 || strcmp(date, "1970-01-01")) return 3;
    wchar_t wide_date[11];
    if (wcsftime(wide_date, 11, L"%Y-%m-%d", &utc) != 10 || wcscmp(wide_date, L"1970-01-01")) return 9;
    utc.tm_sec = 42;
    if (difftime(timegm(&utc), epoch) != 42.0) return 4;

    struct timespec now, resolution;
    if (timespec_get(&now, TIME_UTC) != TIME_UTC || now.tv_nsec < 0 || now.tv_nsec >= 1000000000) return 5;
    if (timespec_getres(&resolution, TIME_UTC) != TIME_UTC ||
        timespec_getres(NULL, TIME_UTC) != TIME_UTC) return 6;
    if (resolution.tv_sec < 0 || resolution.tv_nsec < 0 || resolution.tv_nsec >= 1000000000) return 7;
    if (timespec_get(&now, 0) != 0 || timespec_getres(&resolution, 0) != 0) return 8;
    return 42;
}
`
	unit := TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{unit}, compile.TargetSpec{}, flavor)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		assertProgramResult(t, p, "entry", 42)
	}
}
