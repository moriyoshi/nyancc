//go:build linux && (amd64 || arm64)

package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func TestC23PrintfFallbackSelection(t *testing.T) {
	unit, err := translateIntUnitForTarget(TranslationUnit{Source: `int snprintf(char *, unsigned long, const char *, ...);
int swprintf(int *, unsigned long, const int *, ...);
int call(char *p, int *w) { return snprintf(p, 10, "%w8d", 1) + swprintf(w, 10, L"%wf32d", 2); }
`}, "amd64")
	if err != nil {
		t.Fatal(err)
	}
	lookup := func(string) (uintptr, error) { return 1, nil }
	modern := func(func(string) (uintptr, error)) bool { return true }
	old := func(func(string) (uintptr, error)) bool { return false }
	for _, tc := range []struct {
		name    string
		probe   func(func(string) (uintptr, error)) bool
		symbols NativeSymbols
		want    int
	}{
		{"native", modern, NativeSymbols{}, 1},
		{"fallback", old, NativeSymbols{}, 2},
		{"override", old, NativeSymbols{Functions: map[string]uintptr{"snprintf": 1, "swprintf": 1}}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := appendStandardLibraryC23([]*frontend.IntTranslationUnit{unit}, tc.symbols, "amd64", lookup, c23CapabilityProbes{printf: tc.probe})
			if err != nil || len(got) != tc.want {
				t.Fatalf("got %d units: %v", len(got), err)
			}
			if tc.want == 2 {
				defs := map[string]bool{}
				for _, decl := range got[1].Declarations {
					if isC23Printer(decl.Name) && decl.Definition != nil {
						defs[decl.Name] = true
					}
				}
				if len(defs) != 2 || !defs["snprintf"] || !defs["swprintf"] {
					t.Fatalf("unexpected definitions: %v", defs)
				}
			}
		})
	}
	got, err := appendStandardLibraryC23([]*frontend.IntTranslationUnit{unit}, NativeSymbols{Functions: map[string]uintptr{"snprintf": 1}}, "amd64", lookup, c23CapabilityProbes{printf: old})
	if err != nil || len(got) != 2 {
		t.Fatalf("partial override: %d units, %v", len(got), err)
	}
	for _, decl := range got[1].Declarations {
		if decl.Name == "snprintf" && decl.Definition != nil {
			t.Fatal("fallback replaced the caller's snprintf")
		}
	}
}

func TestC23PrintfNativeDispatch(t *testing.T) {
	requireJITHost(t)
	source := `#include <stdio.h>
#include <stdint.h>
#include <wchar.h>
#include <string.h>
int entry(void) {
 char b[40]; wchar_t w[40];
 if (snprintf(b, sizeof b, "%w8d %wf32u", 257, (uint_fast32_t)4294967297UL) != 12 || strcmp(b, "1 4294967297")) return 1;
 if (swprintf(w, 40, L"%w8d %wf32u", 257, (uint_fast32_t)4294967297UL) != 12 || wcscmp(w, L"1 4294967297")) return 2;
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
