package nyancc

import (
	"testing"
)

func TestComplexHeaderStaticInitializers(t *testing.T) {
	source := `#include <complex.h>
static double complex z = CMPLX(1.0, -2.0);
static float complex i = I;
constexpr long double complex c = CMPLXL(1.0L, 2.0L);
static long double complex d = c;
`
	if _, err := translateIntUnit(TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}); err != nil {
		t.Fatal(err)
	}
}
