package frontend

import "testing"

func TestExternGoDeclarations(t *testing.T) {
	const source = `
extern "Go" int entry(int), alternate(int);
int entry(int n) { return n; }
extern "Go" int defined(int n) { return entry(n); }
int c_only(int n) { return n; }
`
	unit, err := parseUnitTest(t, source)
	if err != nil {
		t.Fatal(err)
	}
	linked, err := CollectIntSymbols([]*IntTranslationUnit{unit}, NativeSymbols{}, nil, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(linked.GoExports) != 2 || !linked.GoExports["entry"] || !linked.GoExports["defined"] {
		t.Fatalf("unexpected Go exports %v", linked.GoExports)
	}
}
