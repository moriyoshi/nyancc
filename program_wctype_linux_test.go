//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestHostedWctype(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	const source = `
#include <wctype.h>
#include <wctype.h>
static_assert(sizeof(wint_t) == 4 && sizeof(wctype_t) == 8 && sizeof(wctrans_t) == 8);
static_assert(_Generic(WEOF, wint_t: 1, default: 0));
static_assert(WEOF == (wint_t)-1);
static int (*classify)(wint_t) = iswalpha;
int entry(void) {
    if (!iswalnum('8') || !classify('a') || !iswblank(' ') || !iswcntrl('\n')) return 1;
    if (!iswdigit('8') || !iswgraph('!') || !iswlower('a') || !iswprint(' ')) return 2;
    if (!iswpunct('!') || !iswspace('\n') || !iswupper('A') || !iswxdigit('F')) return 3;
    if (iswalpha('8') || iswdigit('a') || iswalpha(WEOF)) return 4;
    if (towlower('A') != 'a' || towupper('a') != 'A' || towupper(WEOF) != WEOF) return 5;
    wctype_t alpha = wctype("alpha");
    if (!alpha || !iswctype('a', alpha) || iswctype('8', alpha)) return 6;
    if (wctype("not-a-class") != 0 || iswctype('a', 0)) return 7;
    wctrans_t upper = wctrans("toupper");
    if (!upper || towctrans('a', upper) != 'A' || wctrans("not-a-map") != 0) return 8;
    if (towctrans('a', (wctrans_t)0) != 'a' || towctrans(WEOF, (wctrans_t)0) != WEOF) return 9;
    return 42;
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
			assertProgramResult(t, p, "entry", 42)
		})
	}
}
