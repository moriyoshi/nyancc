package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestProgramStdbit(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	source := `#include <stdbit.h>
#include <stdbit.h>
static_assert(__STDC_VERSION_STDBIT_H__ == 202311L);
static_assert(__STDC_ENDIAN_NATIVE__ == __STDC_ENDIAN_LITTLE__);
static_assert(_Generic(stdc_bit_floor((unsigned char)1), unsigned char: 1, default: 0));
static_assert(_Generic(stdc_bit_ceil((unsigned _BitInt(16))1), unsigned _BitInt(16): 1, default: 0));
unsigned int (*get_count(void))(unsigned char);
int entry(void) {
  unsigned char c = 0; unsigned short s = 0xffff; unsigned int i = 0x100; unsigned long l = 1UL << 63;
  unsigned long long q = ~0ULL;
  unsigned _BitInt(8) b = 128;
  if (stdc_leading_zeros(c++) != 8 || c != 1) return 1;
  if (stdc_leading_ones(s) != 16 || stdc_trailing_ones(s) != 16) return 2;
  if (stdc_trailing_zeros(i) != 8 || stdc_first_leading_one(i) != 24 || stdc_first_trailing_one(i) != 9) return 3;
  if (stdc_first_leading_zero(s) != 0 || stdc_first_trailing_zero(s) != 0) return 4;
  if (stdc_count_ones(q) != 64 || stdc_count_zeros(q) != 0 || stdc_leading_zeros(l) != 0) return 5;
  if (!stdc_has_single_bit(l) || stdc_bit_width(l) != 64 || stdc_bit_floor(l | 1UL) != l) return 6;
  if (stdc_bit_ceil((unsigned char)129) != 0 || stdc_bit_ceil((unsigned short)0) != 1 || stdc_bit_ceil(257U) != 512U) return 7;
  if (stdc_bit_floor(b) != b || stdc_leading_zeros(b) != 0 || stdc_bit_ceil(b) != b) return 8;
  if (stdc_first_leading_one((unsigned long long)0) != 0 || stdc_first_trailing_one(0U) != 0) return 9;
  if (stdc_leading_ones((unsigned char)0xf0) != 4 || stdc_trailing_ones((unsigned char)7) != 3) return 10;
  if (stdc_first_leading_zero((unsigned char)0xf0) != 5 || stdc_first_trailing_zero((unsigned char)7) != 4) return 11;
  if (stdc_count_ones((unsigned short)0x8001) != 2 || stdc_count_zeros((unsigned int)1) != 31) return 12;
  if (stdc_bit_width((unsigned long long)0) != 0 || stdc_bit_floor((unsigned char)0) != 0 || stdc_has_single_bit(0U)) return 13;
  if (stdc_leading_zeros((unsigned _BitInt(16))1) != 15 || stdc_count_ones((unsigned _BitInt(32))3) != 2 || stdc_trailing_zeros((unsigned _BitInt(64))0) != 64) return 14;
  if (get_count() != &stdc_count_ones_uc || get_count()(7) != 3) return 15;
  return 42;
}
`
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			options := SourceOptions{IncludeFS: StandardHeaders()}
			p, err := CompileProgram([]TranslationUnit{
				{Source: source, Options: options},
				{Source: "#include <stdbit.h>\nunsigned int (*get_count(void))(unsigned char) { return &stdc_count_ones_uc; }\n", Options: options},
			}, compile.TargetSpec{}, tc.flavor)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "entry", 42)
		})
	}
}
