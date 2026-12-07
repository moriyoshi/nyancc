//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestHostedLocale(t *testing.T) {
	requireJITHost(t)
	const source = `
#include <limits.h>
#include <locale.h>
int locale_check(void) {
    char *name = setlocale(LC_NUMERIC, 0);
    if (!name || !name[0]) return 1;
    struct lconv *lc = localeconv();
    if (!lc || !lc->decimal_point || !lc->decimal_point[0]) return 2;
    if (!lc->thousands_sep || !lc->grouping || !lc->int_curr_symbol ||
        !lc->currency_symbol || !lc->mon_decimal_point || !lc->mon_thousands_sep ||
        !lc->mon_grouping || !lc->positive_sign || !lc->negative_sign) return 3;
    char *monetary = setlocale(LC_MONETARY, 0);
    if (monetary && monetary[0] == 'C' && !monetary[1] &&
        (lc->frac_digits != CHAR_MAX || lc->int_frac_digits != CHAR_MAX ||
         lc->p_cs_precedes != CHAR_MAX || lc->int_n_sign_posn != CHAR_MAX)) return 4;
    return 0;
}
`
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, tc.flavor)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "locale_check", 0)
		})
	}
}
