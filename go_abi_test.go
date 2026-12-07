package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"strings"
	"testing"
)

func goABIParse(t *testing.T, source string) (*frontend.IntTranslationUnit, error) {
	t.Helper()
	unit, err := translateIntUnitForTarget(TranslationUnit{Source: source, Options: SourceOptions{Name: "t.c", IncludeFS: StandardHeaders(), Warning: func(string) {}}}, "arm64")
	return unit, err
}

func goABIDecl(unit *frontend.IntTranslationUnit, name string) *frontend.IntFunctionDecl {
	for _, decl := range unit.Declarations {
		if decl.Name == name {
			return decl
		}
	}
	return nil
}

func TestGoABIAttributeSpellings(t *testing.T) {
	for _, source := range []string{
		`[[nyancc::go_abi]] int f(int x) { return x; }`,
		`[[nyancc::__go_abi__]] int f(int x) { return x; }`,
		`__attribute__((nyancc_go_abi)) int f(int x) { return x; }`,
		`__attribute__((__nyancc_go_abi__)) int f(int x) { return x; }`,
		`[[gnu::nyancc_go_abi]] int f(int x) { return x; }`,
		`__attribute__((nyancc_go_abi)) int f(int x); __attribute__((nyancc_go_abi)) int f(int x) { return x; }`,
		`#define ABI [[nyancc::go_abi]]
ABI int f(int x) { return x; }`,
		`#define CAT2(a, b) a##b
#define ABI [[nyancc::CAT2(go_, abi)]]
ABI int f(int x) { return x; }`,
		`#define ATTR(...) __attribute__((__VA_ARGS__))
ATTR(nyancc_go_abi) static int f(int x) { return x; }`,
		`[[nyancc::go_abi]] extern "Go" int f(int x) { return x; }`,
		`[[nyancc::go_abi, nyancc::async_signal_unsafe]] int f(int x) { return x; }`,
		`[[nyancc::go_abi]] int f(int x); [[nyancc::go_abi]] int f(int x) { return x; }`,
	} {
		unit, err := goABIParse(t, source)
		if err != nil {
			t.Errorf("%s: %v", source, err)
			continue
		}
		decl := goABIDecl(unit, "f")
		if decl == nil || !decl.GoABI || decl.Definition == nil || !decl.Definition.GoABI {
			t.Errorf("%s: attribute not recorded", source)
		}
	}
}

func TestGoABIAttributeQueries(t *testing.T) {
	const source = `
#if !__has_c_attribute(nyancc::go_abi) || !__has_c_attribute(nyancc::__go_abi__) || !__has_attribute(nyancc_go_abi) || !__has_c_attribute(gnu::nyancc_go_abi)
#error go_abi is not known
#endif
#if __has_c_attribute(nyancc::go_api) || __has_c_attribute(nyancc::go_abi_x)
#error unknown attribute reported
#endif
int f(void) { return 0; }
`
	if _, err := goABIParse(t, source); err != nil {
		t.Fatal(err)
	}
}

func TestGoABIAttributeRefusals(t *testing.T) {
	for _, tc := range []struct{ source, want string }{
		{`[[nyancc::go_abi]] int x;`, "applies only to function"},
		{`int [[nyancc::go_abi]] x;`, "applies only to function"},
		{`[[nyancc::go_abi]] typedef int f(void);`, "applies only to function"},
		{`typedef int (*fp)(void) __attribute__((nyancc_go_abi));`, "applies only to function"},
		{`struct [[nyancc::go_abi]] s { int a; };`, "applies only to function"},
		{`int f(void) { [[nyancc::go_abi]] int x = 0; return x; }`, "applies only to function"},
		{`int f(void) { [[nyancc::go_abi]] return 0; }`, "applies only to function"},
		{`int f(void) { [[nyancc::go_abi]] int g(void); return g(); }`, "file-scope"},
		{`[[nyancc::go_abi]] int main(void) { return 0; }`, `"main" cannot be`},
		{`[[nyancc::go_abi]] int f(int n, ...) { return n; }`, "variadic"},
		{`[[nyancc::go_abi]] int f(int n, ...);`, "variadic"},
		{`[[nyancc::go_abi]] inline int f(int n) { return n; }`, "inline"},
		{`[[nyancc::go_abi, nyancc::signal_handler]] void f(int n);`, "signal_handler"},
		{`[[nyancc::go_abi, nyancc::async_signal_safe]] int f(int n);`, "async_signal_safe"},
		{`[[nyancc::go_abi(1)]] int f(int n);`, "does not accept arguments"},
		{`int f(int n); [[nyancc::go_abi]] int f(int n) { return n; }`, "first declaration"},
		{`[[nyancc::go_abi]] int f(int n); int f(int n) { return n; }`, "must specify nyancc::go_abi"},
		{`[[nyancc::go_abi]] int f(int n); int g(void) { int f(int); return f(1); }`, "must specify nyancc::go_abi"},
	} {
		_, err := goABIParse(t, tc.source)
		if err == nil {
			t.Errorf("accepted %s", tc.source)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) || !strings.HasPrefix(err.Error(), "t.c:") {
			t.Errorf("%s: want %q with a position, got %v", tc.source, tc.want, err)
		}
	}
}

func TestGoABIAttributeMacroDiagnosticNamesExpansion(t *testing.T) {
	_, err := goABIParse(t, "#define ABI [[nyancc::go_abi]]\nABI int x;\n")
	if err == nil || !strings.Contains(err.Error(), "expansion of macro") {
		t.Fatalf("want a macro expansion note, got %v", err)
	}
}
