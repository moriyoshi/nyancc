//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"bytes"
	"math"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileProgramOutboundStackArguments(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	libc, err := purego.Dlopen("libc.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Skipf("GNU libc unavailable: %v", err)
	}
	defer purego.Dlclose(libc)
	snprintf, err := purego.Dlsym(libc, "snprintf")
	if err != nil {
		t.Fatal(err)
	}

	const source = `
#include <stdio.h>
#include <stdarg.h>
static int (*formatter)(char *, size_t, const char *, ...) = snprintf;
#define VALUES 1, 1.5, 2, 2.5, 3, 3.5, 4, 4.5, 5, 5.5, \
               6, 6.5, 7, 7.5, 8, 8.5, 9, 9.5, 10, 10.5
#define FORMAT "%d %.1f %d %.1f %d %.1f %d %.1f %d %.1f " \
               "%d %.1f %d %.1f %d %.1f %d %.1f %d %.1f"
int direct(char *out) { return snprintf(out, 128, FORMAT, VALUES); }
int indirect(char *out) { return formatter(out, 128, FORMAT, VALUES); }

double sum(long a, long b, long c, long d, long e, long f, long g, long h, long i, ...) {
    va_list ap;
    va_start(ap);
    long extra = va_arg(ap, long);
    double x = va_arg(ap, double);
    double y = va_arg(ap, double);
    va_end(ap);
    return a + b + c + d + e + f + g + h + i + extra + x + y;
}
static double (*sum_ptr)(long, long, long, long, long, long, long, long, long, ...) = sum;
double call_sum(void) { return sum(1, 2, 3, 4, 5, 6, 7, 8, 9, 10L, 1.25, 2.5); }
double call_sum_indirect(void) { return sum_ptr(1, 2, 3, 4, 5, 6, 7, 8, 9, 10L, 1.25, 2.5); }
`
	const want = "1 1.5 2 2.5 3 3.5 4 4.5 5 5.5 6 6.5 7 7.5 8 8.5 9 9.5 10 10.5"
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			unit := TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}
			p, err := CompileProgramWithSymbols([]TranslationUnit{unit}, compile.TargetSpec{}, tc.flavor, NativeSymbols{Functions: map[string]uintptr{"snprintf": snprintf}})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			for _, name := range []string{"direct", "indirect"} {
				t.Run(name, func(t *testing.T) {
					var out [128]byte
					n, err := p.Call(name, execution.Words(&out[0])...)
					if err != nil || n != uintptr(len(want)) || !bytes.Equal(out[:len(want)+1], append([]byte(want), 0)) {
						t.Fatalf("%s = %d, %v, output %q; want %d, %q", name, n, err, out[:len(want)+1], len(want), want)
					}
				})
			}
			for _, name := range []string{"call_sum", "call_sum_indirect"} {
				t.Run(name, func(t *testing.T) {
					word, err := p.Call(name)
					if got := math.Float64frombits(uint64(word)); err != nil || got != 58.75 {
						t.Fatalf("%s = %g, %v; want 58.75", name, got, err)
					}
				})
			}
		})
	}
}
