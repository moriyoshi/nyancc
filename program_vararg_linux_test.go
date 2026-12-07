//go:build linux

package nyancc

import (
	"bytes"
	"math"
	"runtime"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileProgramHostVariadicCalls(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	if runtime.GOARCH == "ppc64le" {
		t.Skip("variadic C calls require an ELFv2 parameter save area")
	}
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
static int (*formatter)(char *, size_t, const char *, ...) = snprintf;
int direct(char *out) {
    signed char a = -7;
    unsigned short b = 60000;
    float x = 1.25f;
    return snprintf(out, 64, "%d %d %.2f", a, b, x);
}
int indirect(char *out) {
    signed char a = -7;
    unsigned short b = 60000;
    float x = 1.25f;
    return formatter(out, 64, "%d %d %.2f", a, b, x);
}
double floating_entry(char *out, float x) {
    int count = snprintf(out, 64, "%d %d %.2f", (signed char)-7, (unsigned short)60000, x);
    return count == 13 ? x + 1.0 : -1.0;
}
int local_buffer(void) {
    char out[32];
    int count = snprintf(out, sizeof out, "%.2f", 1.25f);
    return count == 4 && out[0] == '1' && out[1] == '.' &&
        out[2] == '2' && out[3] == '5' && out[4] == 0;
}
`
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			unit := TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}
			prog, err := CompileProgramWithSymbols([]TranslationUnit{unit}, compile.TargetSpec{}, tc.abi, NativeSymbols{
				Functions: map[string]uintptr{"snprintf": snprintf},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer prog.Close()
			if got, err := prog.Call("local_buffer"); err != nil || got != 1 {
				t.Fatalf("local_buffer = %d, %v; want 1", got, err)
			}
			t.Run("floating_entry", func(t *testing.T) {
				var out [64]byte
				raw, err := prog.Call("floating_entry", execution.Words(&out[0], math.Float32bits(1.25))...)
				if got := math.Float64frombits(uint64(raw)); err != nil || got != 2.25 {
					t.Fatalf("floating_entry = %g, %v; want 2.25", got, err)
				}
			})
			for _, name := range []string{"direct", "indirect"} {
				t.Run(name, func(t *testing.T) {
					var out [64]byte
					got, err := prog.Call(name, execution.Words(&out[0])...)
					if err != nil {
						t.Fatal(err)
					}
					const want = "-7 60000 1.25"
					if got != uintptr(len(want)) || !bytes.Equal(out[:len(want)+1], append([]byte(want), 0)) {
						t.Fatalf("%s returned %d, wrote %q, want %d and %q", name, got, out[:len(want)+1], len(want), want)
					}
				})
			}
		})
	}
}
