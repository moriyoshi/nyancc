package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func TestComplexLibraryFallbackAndOverrides(t *testing.T) {
	const source = `double creal(double _Complex); double cimag(double _Complex);
 double (*get_real(void))(double _Complex) { return &creal; }`
	for _, arch := range []string{"amd64", "arm64"} {
		unit, err := translateIntUnitForTarget(TranslationUnit{Source: source + "\n"}, arch)
		if err != nil {
			t.Fatalf("%s: %v", arch, err)
		}
		units, err := appendStandardLibrary([]*frontend.IntTranslationUnit{unit}, NativeSymbols{Functions: map[string]uintptr{"creal": 1}}, arch, false)
		if err != nil {
			t.Fatalf("%s: %v", arch, err)
		}
		if len(units) != 2 {
			t.Fatalf("%s: expected library, got %d units", arch, len(units))
		}
		var seenReal, seenImag bool
		for _, fn := range units[1].Declarations {
			if fn.Name == "creal" {
				seenReal = fn.Definition == nil
			}
			if fn.Name == "cimag" {
				seenImag = fn.Definition != nil
			}
		}
		if !seenReal || !seenImag {
			t.Errorf("%s: override or fallback missing", arch)
		}
		units, err = appendStandardLibrary([]*frontend.IntTranslationUnit{unit}, NativeSymbols{Functions: map[string]uintptr{"creal": 1, "cimag": 2}}, arch, false)
		if err != nil || len(units) != 1 {
			t.Errorf("%s: unnecessary library: %d, %v", arch, len(units), err)
		}
	}
}

func TestComplexLibraryAddressableFunctions(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	source := `#include <complex.h>
 double (*real_pointer(void))(double complex) { return &creal; }
 int entry(void) {
  double complex z = CMPLX(3.0, -4.0);
  double (*f)(double complex) = real_pointer();
  if (f(z) != 3.0 || cimag(z) != -4.0) return 1;
  z = conj(z);
  if (creal(z) != 3.0 || cimag(z) != 4.0) return 2;
  z = cproj(z);
  if (creal(z) != 3.0 || cimag(z) != 4.0) return 3;
  return 42;
 }
`
	p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, abi.C)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	assertProgramResult(t, p, "entry", 42)
}
