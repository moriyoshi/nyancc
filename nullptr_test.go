package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestNullptrConversionsAndStorage(t *testing.T) {
	requireJITHost(t)
	source := `#include <stddef.h>
nullptr_t stored = nullptr;
int *global = nullptr;
nullptr_t identity(nullptr_t x) { return x; }
int entry(int n) {
    nullptr_t x = 0;
    int side = 0;
    int *p = (side++, identity(x));
    bool b = x;
    return (sizeof(x) == sizeof(char *)) + (alignof(nullptr_t) == alignof(char *))
        + (x == nullptr) + (x == 0) + (x == (void *)0)
        + (p == x) + (global == stored) + (!x) + (!b) + side
        + ((n ? x : nullptr) == nullptr) + ((n ? p : x) == nullptr);
}
`
	p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, abi.C)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	assertProgramResult(t, p, "entry", 12, 1)
	assertProgramResult(t, p, "entry", 12, 0)
}

func TestNullptrInvalidConversions(t *testing.T) {
	cases := []string{
		"int f(void) { return (int)nullptr; }",
		"int f(void) { return nullptr + 1; }",
		"int f(void) { return nullptr < nullptr; }",
		"int f(void) { return nullptr == 1; }",
		"int f(void) { return (1 ? nullptr : 0) == nullptr; }",
		"#include <stddef.h>\nint f(int *p) { nullptr_t n = p; return 0; }",
		"#include <stddef.h>\nint f(int *p) { return (nullptr_t)p == nullptr; }",
		"_Static_assert(!nullptr, \"not an integer constant expression\");",
	}
	for _, source := range cases {
		_, err := CompileProgram([]TranslationUnit{{Source: source + "\n", Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, abi.C)
		if err == nil {
			t.Errorf("accepted invalid source: %s", source)
		}
	}
}
