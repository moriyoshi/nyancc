package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"testing"
)

func TestMathHeaderTargets(t *testing.T) {
	const source = `
#include <math.h>
#include <math.h>
static_assert(__STDC_VERSION_MATH_H__ == 202311L);
static_assert(FP_NAN != FP_INFINITE && FP_ZERO != FP_NORMAL);
static_assert(FP_INT_UPWARD != FP_INT_DOWNWARD);
static_assert(_Generic((float_t)0, float: 1, default: 0));
static_assert(_Generic((double_t)0, double: 1, default: 0));
static_assert(_Generic(fromfp(1., 0, 32), double: 1, default: 0));
static_assert(_Generic(fromfpf(1.f, 0, 32), float: 1, default: 0));
static_assert(_Generic(fadd(1., 2.), float: 1, default: 0));
static_assert(_Generic(dsqrtl(1.L), double: 1, default: 0));
int classify(float x, double y, long double z) {
 return fpclassify(x) + signbit(y) + issignaling(z) + iscanonical(z)
  + isfinite(x) + isinf(y) + isnan(z) + isnormal(x) + issubnormal(y) + iszero(z)
  + isgreater(x, y) + isgreaterequal(x, y) + isless(x, y)
  + islessequal(x, y) + islessgreater(x, y) + isunordered(x, y) + iseqsig(x, z);
}
`
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			tokens, err := frontend.PreprocessSourceForTarget(source, SourceOptions{IncludeFS: StandardHeaders()}, frontend.TargetFor(arch))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := frontend.ParseIntTranslationUnitForTarget(tokens, frontend.TargetFor(arch)); err != nil {
				t.Fatal(err)
			}
		})
	}
}
