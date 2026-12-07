//go:build linux && (amd64 || arm64)

package nyancc

import (
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func TestC23TimeFallbackSelection(t *testing.T) {
	unit, err := translateIntUnitForTarget(TranslationUnit{Source: `#include <time.h>
int call(struct timespec *p) { return timespec_getres(p, TIME_UTC); }
`, Options: SourceOptions{IncludeFS: StandardHeaders()}}, "amd64")
	if err != nil {
		t.Fatal(err)
	}
	units := []*frontend.IntTranslationUnit{unit}
	modern := func(string) (uintptr, error) { return 1, nil }
	missing := func(name string) (uintptr, error) {
		if name == "timespec_getres" {
			return 0, nil
		}
		return 1, nil
	}
	for _, tc := range []struct {
		name    string
		lookup  func(string) (uintptr, error)
		symbols NativeSymbols
		want    int
	}{
		{"modern", modern, NativeSymbols{}, 1},
		{"missing", missing, NativeSymbols{}, 2},
		{"override", missing, NativeSymbols{Functions: map[string]uintptr{"timespec_getres": 1}}, 1},
	} {
		got, err := appendStandardLibraryC23(units, tc.symbols, "amd64", tc.lookup)
		if err != nil || len(got) != tc.want {
			t.Fatalf("%s: %d units, %v", tc.name, len(got), err)
		}
	}
}

func TestC23TimeFallback(t *testing.T) {
	const source = `
#include <time.h>
int clock_getres(int, struct timespec *);
int entry(void) {
    struct timespec got = { 123, 456 }, expected, again;
    if (timespec_getres(&got, 0) != 0 || got.tv_sec != 123 || got.tv_nsec != 456) return 1;
    if (timespec_getres(0, TIME_UTC) != TIME_UTC) return 2;
    if (clock_getres(0, &expected) != 0) return 3;
    if (timespec_getres(&got, TIME_UTC) != TIME_UTC) return 4;
    if (timespec_getres(&again, TIME_UTC) != TIME_UTC) return 5;
    if (got.tv_sec != expected.tv_sec || got.tv_nsec != expected.tv_nsec ||
        got.tv_sec != again.tv_sec || got.tv_nsec != again.tv_nsec) return 6;
    return 0;
}
`
	units := []TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}},
		{Source: timeImplementation, Options: SourceOptions{IncludeFS: StandardHeaders()}}}
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram(units, compile.TargetSpec{}, flavor)
		if err != nil {
			t.Fatal(err)
		}
		assertProgramResult(t, p, "entry", 0)
		p.Close()
	}
	t.Run("ELF", func(t *testing.T) {
		dir := t.TempDir()
		object := writeObjectFixture(t, dir, "time.o", source, abi.C)
		module := loadObjectFixture(t, dir, object)
		var entry func() int32
		purego.RegisterLibFunc(&entry, module, "entry")
		if got := entry(); got != 0 {
			t.Fatalf("ELF time fallback returned %d", got)
		}
	})
}

// A host C library whose timespec_get supports only TIME_UTC (glibc before
// 2.41) gets the bundled implementation of the optional time bases.
func TestC23TimeBasesFallbackSelection(t *testing.T) {
	unit, err := translateIntUnitForTarget(TranslationUnit{Source: `#include <time.h>
int call(struct timespec *p) { return timespec_get(p, TIME_MONOTONIC); }
`, Options: SourceOptions{IncludeFS: StandardHeaders()}}, "amd64")
	if err != nil {
		t.Fatal(err)
	}
	units := []*frontend.IntTranslationUnit{unit}
	present := func(string) (uintptr, error) { return 1, nil }
	for _, tc := range []struct {
		name    string
		probe   func(func(string) (uintptr, error)) bool
		symbols NativeSymbols
		want    int
	}{
		{"modern", func(func(string) (uintptr, error)) bool { return true }, NativeSymbols{}, 1},
		{"utc only", func(func(string) (uintptr, error)) bool { return false }, NativeSymbols{}, 2},
		{"override", func(func(string) (uintptr, error)) bool { return false }, NativeSymbols{Functions: map[string]uintptr{"timespec_get": 1}}, 1},
	} {
		got, err := appendStandardLibraryC23(units, tc.symbols, "amd64", present, c23CapabilityProbes{time: tc.probe})
		if err != nil || len(got) != tc.want {
			t.Fatalf("%s: %d units, %v", tc.name, len(got), err)
		}
	}
}
