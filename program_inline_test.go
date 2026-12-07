package nyancc

import (
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func TestCompileProgramInlineDefinitions(t *testing.T) {
	requireJITHost(t)
	sources := []TranslationUnit{
		{Source: `
inline int choose(int x) { static const int local = 3; return x + local; }
int from_first(void) { return choose(7); }
int (*address_from_first(void))(int) { return &choose; }
static inline int local(void) { static int n = 39; return ++n; }
int first_local(void) { return local(); }
inline int upgraded(void) { return 42; }
extern int upgraded(void);
inline int not_exported(void) { return __func__[0]; }
`},
		{Source: `
inline int choose(int x) { return x + 9; }
int from_second(void) { return choose(7); }
static inline int local(void) { static int n = 41; return ++n; }
int second_local(void) { return local(); }
`},
		{Source: `
extern inline int choose(int x) { return x + 35; }
int (*address_from_first(void))(int);
int same_address(void) { return address_from_first() == &choose; }
`},
	}
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram(sources, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "from_first", 42)
			assertProgramResult(t, p, "from_second", 42)
			assertProgramResult(t, p, "choose", 42, 7)
			assertProgramResult(t, p, "first_local", 40)
			assertProgramResult(t, p, "second_local", 42)
			assertProgramResult(t, p, "first_local", 41)
			assertProgramResult(t, p, "upgraded", 42)
			assertProgramResult(t, p, "same_address", 1)
			if _, err := p.Call("not_exported"); err == nil {
				t.Fatal("inline-only function has an external entry")
			}
		})
	}
}

func TestInlineDefinitionsRequireExternalSymbols(t *testing.T) {
	for _, source := range []string{
		`inline int f(void) { return 1; } int entry(void) { return f(); }`,
		`int f(void); inline int g(void) { return f(); } int entry(void) { return 0; }`,
	} {
		unit, err := translateIntUnit(TranslationUnit{Source: source + "\n"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := frontend.LinkIntTranslationUnits([]*frontend.IntTranslationUnit{unit}); err == nil || !strings.Contains(err.Error(), `undefined function "f"`) {
			t.Errorf("%s: %v", source, err)
		}
	}
}

func TestCompilePredefinedFunctionName(t *testing.T) {
	requireJITHost(t)
	const source = `
static const char *first(void) {
    static const char *saved = __func__;
    static_assert(sizeof __func__ == sizeof "first");
    static_assert(_Generic(&__func__, const char (*)[6]: 1, default: 0));
    return (saved == &__func__[0]) ? saved : nullptr;
}
static const char *other(void) { return __func__; }
int entry(void) {
    const char *a = first();
    const char *b = other();
    return a != nullptr && a == first() && a != b && a[0] == 'f' && a[5] == '\0' && b[0] == 'o';
}
`
	for _, convention := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, convention)
		if err != nil {
			t.Fatal(err)
		}
		assertProgramResult(t, p, "entry", 1)
		p.Close()
	}
}
