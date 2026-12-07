package nyancc

import (
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestHostedMainRejectsFunctionSpecifiers(t *testing.T) {
	for _, source := range []string{
		`extern inline int main(void) { return 0; }`,
		`_Noreturn int main(void);`,
		`extern inline int main(void); int main(void) { return 0; }`,
		`int main(void); extern inline int main(void) { return 0; }`,
		`extern inline int f(void), main(void); int main(void) { return 0; }`,
		`int f(void) { extern inline int main(void); return 0; } int main(void) { return 0; }`,
	} {
		_, err := translateIntUnit(TranslationUnit{Source: source + "\n", Options: SourceOptions{Hosted: true}})
		if err == nil || !strings.Contains(err.Error(), "hosted main declaration cannot have a function specifier") {
			t.Errorf("%s: got %v", source, err)
		}
	}
}

func TestHostedMainSpecifierScopeAndFreestanding(t *testing.T) {
	for _, source := range []string{
		`int main(void) { int main = 7; return main; }`,
		`int main(void) { return 0; } inline int f(void) { return 1; }`,
		`int main(void) { return 0; }`,
	} {
		if _, err := translateIntUnit(TranslationUnit{Source: source + "\n", Options: SourceOptions{Hosted: true}}); err != nil {
			t.Errorf("%s: %v", source, err)
		}
	}
	source := `extern inline int main(void) { return 0; }`
	if _, err := translateIntUnit(TranslationUnit{Source: source + "\n"}); err != nil {
		t.Errorf("freestanding: %v", err)
	}
	if _, err := LowerSource(source+"\n", SourceOptions{Hosted: true}, compile.TargetSpec{}, abi.C); err == nil || !strings.Contains(err.Error(), "hosted main declaration cannot have a function specifier") {
		t.Errorf("LowerSource hosted: %v", err)
	}
}
