//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestHostedStdio(t *testing.T) {
	requireJITHost(t)
	const source = `
#include <stdarg.h>
#include <stdio.h>
static int write_args(FILE *f, const char *fmt, ...) {
    va_list ap;
    va_start(ap);
    int result = vfprintf(f, fmt, ap);
    va_end(ap);
    return result;
}
static int read_args(FILE *f, const char *fmt, ...) {
    va_list ap;
    va_start(ap);
    int result = vfscanf(f, fmt, ap);
    va_end(ap);
    return result;
}
static int scan_args(const char *s, const char *fmt, ...) {
    va_list ap;
    va_start(ap);
    int result = vsscanf(s, fmt, ap);
    va_end(ap);
    return result;
}
int streams(void) {
    FILE *f = tmpfile();
    if (!f) return 1;
    int result = 0;
    fpos_t pos;
    char data[16] = {0};
    if (fprintf(f, "%d ", 42) != 3) result = 2;
    if (fgetpos(f, &pos)) result = 3;
    if (write_args(f, "%s %d", "abc", 17) != 6) result = 4;
    if (fflush(f) || fseek(f, 0, SEEK_SET)) result = 5;
    if (fread(data, 1, 9, f) != 9 || data[0] != '4' || data[3] != 'a' || data[8] != '7') result = 6;
    if (fsetpos(f, &pos)) result = 7;
    int n = 0;
    if (read_args(f, "%*s %d", &n) != 1 || n != 17) result = 8;
    if (fclose(f)) result = 9;
    int m = 0;
    if (scan_args("37", "%d", &m) != 1 || m != 37) result = 10;
    if (!stdin || !stdout || !stderr) result = 11;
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
			assertProgramResult(t, p, "streams", 0)
		})
	}
}
