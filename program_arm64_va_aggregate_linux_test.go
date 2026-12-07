//go:build linux

package nyancc

import (
	"runtime"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestARM64VariadicAggregates(t *testing.T) {
	if runtime.GOARCH != "arm64" {
		t.Skip("requires Linux arm64 AAPCS64")
	}
	requireJITHost(t)
	const source = `
#include <stdarg.h>
struct H3 { double a, b, c; };
struct H4 { double a, b, c, d; };
struct Pair { long a, b; };
struct Large { long a, b, c; };

int homogeneous(int marker, ...) {
    va_list ap;
    va_start(ap);
    struct H3 first = va_arg(ap, struct H3);
    struct H4 second = va_arg(ap, struct H4);
    struct H3 spilled = va_arg(ap, struct H3);
    double after = va_arg(ap, double);
    va_end(ap);
    return marker + (int)(first.a + first.b + first.c + second.a + second.b + second.c + second.d + spilled.a + spilled.b + spilled.c + after);
}
int call_homogeneous(void) {
    struct H3 a = {1, 2, 3};
    struct H4 b = {4, 5, 6, 7};
    struct H3 c = {8, 9, 10};
    return homogeneous(1, a, b, c, 11.0);
}
int general(int marker, ...) {
    va_list ap;
    va_start(ap);
    struct Pair p = va_arg(ap, struct Pair);
    struct Large large = va_arg(ap, struct Large);
    int after = va_arg(ap, int);
    va_end(ap);
    return marker + p.a + p.b + large.a + large.b + large.c + after;
}
int call_general(void) {
    struct Pair p = {2, 3};
    struct Large large = {4, 5, 6};
    return general(1, p, large, 7);
}
`
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			unit := TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}
			p, err := CompileProgram([]TranslationUnit{unit}, compile.TargetSpec{}, tc.flavor)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "call_homogeneous", 67)
			assertProgramResult(t, p, "call_general", 28)
		})
	}
}
