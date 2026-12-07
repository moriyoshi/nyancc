//go:build linux && (amd64 || arm64)

package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func TestC23WscanfFallbackSelection(t *testing.T) {
	unit, err := translateIntUnitForTarget(TranslationUnit{Source: `#include <wchar.h>
int call(const wchar_t *s, int *p) { return swscanf(s, L"%i", p); }
`, Options: SourceOptions{IncludeFS: StandardHeaders()}}, "amd64")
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
		if name == "__isoc23_swscanf" {
			return 0, nil
		}
		return 1, nil
	}
	got, err = appendStandardLibraryC23(units, NativeSymbols{}, "amd64", missing)
	if err != nil || len(got) != 2 {
		t.Fatalf("missing symbol: %d units, %v", len(got), err)
	}
	unsupported := func(func(string) (uintptr, error)) bool { return false }
	got, err = appendStandardLibraryC23(units, NativeSymbols{}, "amd64", modern, c23CapabilityProbes{wideScanf: unsupported})
	if err != nil || len(got) != 2 {
		t.Fatalf("native scanner fails behavioral probe: %d units, %v", len(got), err)
	}
	got, err = appendStandardLibraryC23(units, NativeSymbols{}, "amd64", missing)
	if err != nil {
		t.Fatal(err)
	}
	defs := make(map[string]bool)
	for _, fn := range got[1].Declarations {
		if fn.Definition != nil && isC23WideScanner(fn.Name) {
			defs[fn.Name] = true
		}
	}
	if len(defs) != 1 || !defs["swscanf"] {
		t.Fatalf("wrong fallback definitions: %v", defs)
	}
	got, err = appendStandardLibraryC23(units, NativeSymbols{Functions: map[string]uintptr{"swscanf": 1}}, "amd64", missing)
	if err != nil || len(got) != 1 {
		t.Fatalf("caller override: %d units, %v", len(got), err)
	}
}

func TestC23WscanfHostSelection(t *testing.T) {
	lookup, closeLibc, err := openNativeLibc()
	if err != nil {
		t.Fatal(err)
	}
	defer closeLibc()
	address, err := lookup("__isoc23_swscanf")
	if err != nil || address == 0 || !nativeC23WideScanfSupported(lookup) {
		unit, err := translateIntUnitForTarget(TranslationUnit{Source: `#include <wchar.h>
int call(const wchar_t *s, int *p) { return swscanf(s, L"%i", p); }
`, Options: SourceOptions{IncludeFS: StandardHeaders()}}, "amd64")
		if err != nil {
			t.Fatal(err)
		}
		got, err := appendStandardLibraryC23([]*frontend.IntTranslationUnit{unit}, NativeSymbols{}, "amd64", lookup, c23CapabilityProbes{wideScanf: nativeC23WideScanfSupported})
		if err != nil {
			t.Fatal(err)
		}
		for _, fallback := range got[1:] {
			for _, fn := range fallback.Declarations {
				if fn.Name == "swscanf" && fn.Definition != nil {
					return
				}
			}
		}
		t.Fatal("host fallback did not define swscanf")
	}
	t.Skip("host libc provides a conforming __isoc23_swscanf")
}

func TestC23WscanfFallbackWrappers(t *testing.T) {
	requireJITHost(t)
	const source = `
#include <wchar.h>
#include <stdarg.h>
static int scan(const wchar_t *s, const wchar_t *f, ...) {
    va_list ap; va_start(ap); int n = vswscanf(s, f, ap); va_end(ap); return n;
}
int entry(void) {
    int i = 0, n = -1; wchar_t c = 0;
    if (scan(L"  -0b101!", L"%i%n%lc", &i, &n, &c) != 2 || i != -5 || n != 8 || c != L'!') return 1;
    if (swscanf(L"123", L"%d", &i) != 1 || i != 123) return 2;
    unsigned u = 0;
    if (scan(L"0B1101z", L"%*3b%b%n%lc", &u, &n, &c) != 2 || u != 5 || n != 6 || c != L'z') return 3;
    return 0;
}
int strict(void) {
    int i = 0;
    if (scan(L"7", L"%*d%d", &i) != 0) return 7;
    if (scan(L"", L"%*d%d", &i) != -1) return 8;
    if (scan(L"7", L"7%d", &i) != -1) return 9;
    return 0;
}
`
	units := []TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}, {Source: c23WideScanfImplementation, Options: SourceOptions{IncludeFS: StandardHeaders()}}}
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
