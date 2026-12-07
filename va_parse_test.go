package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"testing"
)

func TestVaBuiltinsAndLayouts(t *testing.T) {
	source := `#include <stdarg.h>
int f(int n, ...) { va_list a, b; va_start(a, n, ignored); va_copy(b, a); int x = va_arg(b, int); va_end(b); va_end(a); return x; }
`
	tokens, err := frontend.PreprocessSourceWithOptions(source, SourceOptions{IncludeFS: StandardHeaders()})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		arch string
		size int
	}{{"amd64", 24}, {"arm64", 32}} {
		u, err := frontend.ParseIntTranslationUnitForTarget(tokens, frontend.TargetFor(tc.arch))
		if err != nil {
			t.Fatalf("%s: %v", tc.arch, err)
		}
		fn := u.Declarations[0].Definition
		if !fn.Variadic || fn.Locals[0].Typ.Size() != tc.size {
			t.Fatalf("%s: bad va_list or variadic flag", tc.arch)
		}
	}
}

func TestVaListAdjustedParameterAMD64(t *testing.T) {
	tokens, err := frontend.PreprocessSourceWithOptions(`#include <stdarg.h>
int get(va_list ap) { return va_arg(ap, int); }
`, SourceOptions{IncludeFS: StandardHeaders()})
	if err != nil {
		t.Fatal(err)
	}
	u, err := frontend.ParseIntTranslationUnitForTarget(tokens, frontend.TargetFor("amd64"))
	if err != nil {
		t.Fatal(err)
	}
	e := u.Declarations[0].Definition.Body
	if e.Op != "va_arg" || !e.Left.Typ.IsPointer() || e.Left.Op != "parameter" {
		t.Fatalf("unexpected va_arg: %#v", e)
	}
}
