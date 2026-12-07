package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestAutoInferenceExecution(t *testing.T) {
	requireJITHost(t)
	source := `
 static auto seed = 40;
 auto source = &seed;
 int value(void) { return 2; }
 int f(void) {
   const int n = 1;
   auto mutable = n;
   mutable++;
   int a[2] = {1, 2};
   auto p = a;
   auto fun = value;
   auto const fixed = 1;
   static auto count = 0;
   count++;
   for (auto i = 0; i < 1; i++) mutable += i;
   return *source + *p + fun() + fixed + mutable + count - 5;
 }
 `
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := CompileProgram([]TranslationUnit{{Source: source + "\n"}}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer prog.Close()
			assertProgramResult(t, prog, "f", 42)
			assertProgramResult(t, prog, "f", 43)
		})
	}
}

func TestAutoInferenceShadowsOuterTypedefWithAttributes(t *testing.T) {
	requireJITHost(t)
	const source = `
typedef long Value;
typedef unsigned long First;
int entry(void) {
    auto Value [[maybe_unused]] = 19;
    static auto First [[maybe_unused]] [[deprecated]] = 23;
    static_assert(_Generic(Value, int: 1, default: 0));
    static_assert(_Generic(First, int: 1, default: 0));
    return Value + First;
}
static_assert(sizeof(Value) == sizeof(long));
static_assert(sizeof(First) == sizeof(unsigned long));
`
	for _, convention := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, convention)
		if err != nil {
			t.Fatal(err)
		}
		assertProgramResult(t, p, "entry", 42)
		p.Close()
	}
}

func TestAutoInferenceConstraints(t *testing.T) {
	good := []string{
		`int f(void) { int a[2]; auto p = a; return sizeof(p)==sizeof(int*); }`,
		`int f(void) { const int a=1; auto x=a; x=2; return x; }`,
		`int f(void) { int a=1; auto restrict p=&a; return *p; }`,
		`int f(void) { auto ((x))=3; return x; }`,
		`extern int x; extern auto x=1; int f(void) { return x; }`,
	}
	for _, source := range good {
		if _, err := translateIntUnit(TranslationUnit{Source: source + "\n"}); err != nil {
			t.Errorf("rejected %s: %v", source, err)
		}
	}
	bad := []string{
		`int f(void) { auto x; return 0; }`,
		`int f(void) { auto x={1}; return 0; }`,
		`int f(void) { auto *x=0; return 0; }`,
		`int f(void) { auto x=x; return 0; }`,
		`int x; int f(void) { auto x=x; return 0; }`,
		`int f(void) { auto const x=1; x=2; return x; }`,
		`int f(void) { auto restrict x=1; return x; }`,
		`int f(void) { extern auto x=1; return x; }`,
	}
	for _, source := range bad {
		if _, err := translateIntUnit(TranslationUnit{Source: source + "\n"}); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
}

func TestAutoInferenceAtomicQualifier(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	const source = `
#include <stdatomic.h>
_Atomic auto shared = 30;
struct Pair { int first; int second; };
int entry(void) {
    auto _Atomic local = 6;
    auto _Atomic(int) explicit = 5;
    int values[2] = {10, 11};
    auto _Atomic ptr = values;
    auto _Atomic pair = (struct Pair){2, 3};
    auto copy = local;
    static_assert(_Generic(&shared, _Atomic int *: 1, default: 0));
    static_assert(_Generic(&local, _Atomic int *: 1, default: 0));
    static_assert(_Generic(&ptr, int * _Atomic *: 1, default: 0));
    static_assert(_Generic(&copy, int *: 1, default: 0));
    if (atomic_fetch_add(&local, 1) != 6 || atomic_fetch_add(&ptr, 1) != values) return -1;
    struct Pair loaded = atomic_load(&pair);
    return atomic_load(&shared) + atomic_load(&local) + atomic_load(&explicit)
         + *atomic_load(&ptr) + loaded.first + loaded.second - 16;
}
`
	for _, convention := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, convention)
		if err != nil {
			t.Fatal(err)
		}
		assertProgramResult(t, p, "entry", 42)
		p.Close()
	}
}
