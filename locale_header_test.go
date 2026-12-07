package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"testing"
)

func TestLocaleHeaderTargets(t *testing.T) {
	const source = `
#include <locale.h>
#include <stddef.h>
#include <limits.h>
#include <locale.h>
static_assert(LC_CTYPE == 0 && LC_NUMERIC == 1 && LC_TIME == 2);
static_assert(LC_COLLATE == 3 && LC_MONETARY == 4 && LC_ALL == 6);
static_assert(LC_MESSAGES == 5 && LC_PAPER == 7 && LC_IDENTIFICATION == 12);
static_assert(MB_LEN_MAX == 16);
static_assert(sizeof(struct lconv) == 96);
static_assert(offsetof(struct lconv, decimal_point) == 0);
static_assert(offsetof(struct lconv, thousands_sep) == 8);
static_assert(offsetof(struct lconv, grouping) == 16);
static_assert(offsetof(struct lconv, int_curr_symbol) == 24);
static_assert(offsetof(struct lconv, currency_symbol) == 32);
static_assert(offsetof(struct lconv, mon_decimal_point) == 40);
static_assert(offsetof(struct lconv, mon_thousands_sep) == 48);
static_assert(offsetof(struct lconv, mon_grouping) == 56);
static_assert(offsetof(struct lconv, positive_sign) == 64);
static_assert(offsetof(struct lconv, negative_sign) == 72);
static_assert(offsetof(struct lconv, int_frac_digits) == 80);
static_assert(offsetof(struct lconv, frac_digits) == 81);
static_assert(offsetof(struct lconv, p_cs_precedes) == 82);
static_assert(offsetof(struct lconv, p_sep_by_space) == 83);
static_assert(offsetof(struct lconv, n_cs_precedes) == 84);
static_assert(offsetof(struct lconv, n_sep_by_space) == 85);
static_assert(offsetof(struct lconv, p_sign_posn) == 86);
static_assert(offsetof(struct lconv, n_sign_posn) == 87);
static_assert(offsetof(struct lconv, int_p_cs_precedes) == 88);
static_assert(offsetof(struct lconv, int_p_sep_by_space) == 89);
static_assert(offsetof(struct lconv, int_n_cs_precedes) == 90);
static_assert(offsetof(struct lconv, int_n_sep_by_space) == 91);
static_assert(offsetof(struct lconv, int_p_sign_posn) == 92);
static_assert(offsetof(struct lconv, int_n_sign_posn) == 93);
static_assert(_Generic(setlocale(0, NULL), char *: 1, default: 0));
static_assert(_Generic(localeconv(), struct lconv *: 1, default: 0));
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
