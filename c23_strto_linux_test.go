//go:build linux && (amd64 || arm64)

package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func TestC23IntegerFallback(t *testing.T) {
	const source = `
#include <errno.h>
#include <inttypes.h>
#include <limits.h>
#include <stdlib.h>
#include <wchar.h>
#define CHECK(x, n) if (!(x)) return n
int entry(void) {
    char *e; wchar_t *w; const char *s;
    errno = 0;
    CHECK(strtol(" \t-0B101x", &e, 0) == -5 && *e == 'x' && errno == 0, 1);
    CHECK(strtoll("+0b11z", &e, 2) == 3 && *e == 'z', 2);
    CHECK(strtoul("-0b10", &e, 0) == ULONG_MAX - 1 && !*e, 3);
    CHECK(strtoull("0b1111111111111111111111111111111111111111111111111111111111111111!", &e, 2) == ULLONG_MAX && *e == '!', 4);
    errno = 0;
    CHECK(strtoumax("-0b10000000000000000000000000000000000000000000000000000000000000000z", &e, 0) == ULLONG_MAX && *e == 'z' && errno == ERANGE, 5);
    errno = 0;
    CHECK(strtoimax("-0b1000000000000000000000000000000000000000000000000000000000000000", &e, 0) == LONG_MIN && !*e && errno == 0, 6);
    CHECK(strtol("0b1111111111111111111111111111111111111111111111111111111111111111z", &e, 0) == LONG_MAX && *e == 'z' && errno == ERANGE, 7);
    errno = 0;
    CHECK(strtoll("-0b1000000000000000000000000000000000000000000000000000000000000001", &e, 0) == LLONG_MIN && errno == ERANGE, 8);
    s = "0b2"; errno = 0;
    CHECK(strtol(s, &e, 0) == 0 && e == s + 1 && errno == 0, 9);
    s = "  +x"; CHECK(strtol(s, &e, 0) == 0 && e == s, 10);
    CHECK(strtol("0b11", &e, 16) == 0xb11 && !*e, 11);
    CHECK(wcstol(L" -0b101!", &w, 0) == -5 && *w == L'!', 12);
    CHECK(wcstoll(L"0B11", &w, 2) == 3 && !*w, 13);
    CHECK(wcstoul(L"-0b1", &w, 2) == ULONG_MAX && !*w, 14);
    CHECK(wcstoull(L"0b101", &w, 0) == 5 && !*w, 15);
    CHECK(wcstoimax(L"0b101", &w, 0) == 5 && !*w, 16);
    CHECK(wcstoumax(L"0b101", &w, 0) == 5 && !*w, 17);
    errno = 0;
    CHECK(wcstoll(L"0b1000000000000000000000000000000000000000000000000000000000000000x", &w, 2) == LLONG_MAX && *w == L'x' && errno == ERANGE, 18);
    return 42;
}
`
	for _, convention := range []abi.Flavor{abi.C, abi.Go} {
		// Run with the compiler's normal selection and explicitly exercise
		// the fallback when testing on a libc that supplies the C23 symbols.
		withFallback := []TranslationUnit{
			{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}},
			{Source: c23StrtoImplementation, Options: SourceOptions{IncludeFS: StandardHeaders()}},
		}
		for _, units := range [][]TranslationUnit{withFallback[:1], withFallback} {
			p, err := CompileProgram(units, compile.TargetSpec{}, convention)
			if err != nil {
				t.Fatal(err)
			}
			assertProgramResult(t, p, "entry", 42)
			p.Close()
		}
	}
}

func TestC23IntegerFallbackSelection(t *testing.T) {
	source := `#include <stdlib.h>
long call(const char *s) { return strtol(s, 0, 0) + strtoll(s, 0, 0); }
`
	unit, err := translateIntUnitForTarget(TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}, "amd64")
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
		if name == "__isoc23_strtol" {
			return 0, nil
		}
		return 1, nil
	}
	got, err = appendStandardLibraryC23(units, NativeSymbols{}, "amd64", missing)
	if err != nil || len(got) != 2 {
		t.Fatalf("missing symbol: %d units, %v", len(got), err)
	}
	defs := make(map[string]bool)
	for _, fn := range got[1].Declarations {
		if fn.Definition != nil {
			defs[fn.Name] = true
		}
	}
	if !defs["strtol"] || defs["strtoll"] {
		t.Fatalf("wrong fallback definitions: %v", defs)
	}
	got, err = appendStandardLibraryC23(units, NativeSymbols{Functions: map[string]uintptr{"strtol": 1}}, "amd64", missing)
	if err != nil || len(got) != 1 {
		t.Fatalf("caller override: %d units, %v", len(got), err)
	}
}
