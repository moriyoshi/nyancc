//go:build linux && (amd64 || arm64)

package nyancc

import (
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
	"testing"
)

func TestC23ScanfFallbackSelection(t *testing.T) {
	unit, err := translateIntUnitForTarget(TranslationUnit{
		Source: `#include <stdio.h>
int call(const char *s, int *p) { return sscanf(s, "%i", p); }
`, Options: SourceOptions{IncludeFS: StandardHeaders()},
	}, "amd64")
	if err != nil {
		t.Fatal(err)
	}
	units := []*frontend.IntTranslationUnit{unit}
	modern := func(string) (uintptr, error) { return 1, nil }
	got, err := appendStandardLibraryC23(units, NativeSymbols{}, "amd64", modern)
	if err != nil || len(got) != 1 {
		t.Fatalf("modern libc: %d units, %v", len(got), err)
	}
	missing := func(name string) (uintptr, error) {
		if name == "__isoc23_sscanf" {
			return 0, nil
		}
		return 1, nil
	}
	got, err = appendStandardLibraryC23(units, NativeSymbols{}, "amd64", missing)
	if err != nil || len(got) != 2 {
		t.Fatalf("missing symbol: %d units, %v", len(got), err)
	}
	unsupported := func(func(string) (uintptr, error)) bool { return false }
	got, err = appendStandardLibraryC23(units, NativeSymbols{}, "amd64", modern, c23CapabilityProbes{narrowScanf: unsupported})
	if err != nil || len(got) != 2 {
		t.Fatalf("native scanner fails behavioral probe: %d units, %v", len(got), err)
	}
	got, err = appendStandardLibraryC23(units, NativeSymbols{}, "amd64", missing)
	if err != nil {
		t.Fatal(err)
	}
	defs := make(map[string]bool)
	for _, fn := range got[1].Declarations {
		if fn.Definition != nil && isC23NarrowScanner(fn.Name) {
			defs[fn.Name] = true
		}
	}
	if len(defs) != 1 || !defs["sscanf"] {
		t.Fatalf("wrong fallback definitions: %v", defs)
	}
	got, err = appendStandardLibraryC23(units, NativeSymbols{Functions: map[string]uintptr{"sscanf": 1}}, "amd64", missing)
	if err != nil || len(got) != 1 {
		t.Fatalf("caller override: %d units, %v", len(got), err)
	}
}

func TestC23ScanfFallbackWrappers(t *testing.T) {
	requireJITHost(t)
	const source = `
#include <stdio.h>
#include <stdarg.h>
#include <stdint.h>
#include <stdlib.h>
static int scan(const char *s, const char *f, ...) {
    va_list ap;
    va_start(ap);
    int n = vsscanf(s, f, ap);
    va_end(ap);
    return n;
}
int entry(void) {
    int i = 0, n = -1; char c = 0;
    if (scan("  -0b101!", "%i%n%c", &i, &n, &c) != 2 || i != -5 || n != 8 || c != '!') return 1;
    if (sscanf("123", "%d", &i) != 1 || i != 123) return 2;
    unsigned u = 0, reordered = 0; int8_t small = 0; uint_fast16_t fast = 0;
    char *p = 0; long double x;
    if (scan("0B1101z", "%*3b%b%n%c", &u, &n, &c) != 2 || u != 5 || n != 6 || c != 'z') return 3;
    if (scan("0b101x", "%1i%n%c", &i, &n, &c) != 2 || i != 0 || n != 1 || c != 'b') return 4;
    if (scan("-12 0b101", "%w8d %wf16b", &small, &fast) != 2 || small != -12 || fast != 5) return 5;
    if (scan("0b11 hello 1.25", "%b %ms %Lf", &u, &p, &x) != 3 || u != 3 || x != 1.25L) return 6;
    free(p);
    if (scan("0b11 0b101", "%2$b %1$b", &u, &reordered) != 2 || reordered != 3 || u != 5) return 7;
    n = -1; if (scan("", "%n%i", &n, &i) != EOF || n != 0) return 8;
    return 0;
}
int strict(void) {
    int i = -1; char c = 0;
    if (scan("0bx", "%i%c", &i, &c) != 0 || i != -1) return 1;
    if (scan("0xx", "%i%c", &i, &c) != 0 || i != -1) return 2;
    if (scan("1", "%*i%i", &i) != 0) return 3;
    if (scan("7", "%*d%d", &i) != 0) return 7;
    if (scan("", "%*d%d", &i) != EOF) return 8;
    if (scan("7", "7%d", &i) != EOF) return 9;
    return 0;
}
`
	units := []TranslationUnit{
		{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}},
		{Source: c23NarrowScanfImplementation, Options: SourceOptions{IncludeFS: StandardHeaders()}},
	}
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		for _, input := range [][]TranslationUnit{units, units[:1]} {
			p, err := CompileProgram(input, compile.TargetSpec{}, flavor)
			if err != nil {
				t.Fatal(err)
			}
			assertProgramResult(t, p, "entry", 0)
			assertProgramResult(t, p, "strict", 0)
			p.Close()
		}
	}
}
