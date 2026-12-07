package frontend

import (
	"strings"
	"testing"
)

func TestThreadLocalDeclarations(t *testing.T) {
	source := `thread_local int x = 3;
 extern _Thread_local int x;
 static _Thread_local int y;
 thread_local auto inferred = 4;
 int f(void) { static thread_local int x = 5; { extern thread_local int x; x++; } return x; }`
	unit, err := parseUnitTest(t, source)
	if err != nil {
		t.Fatal(err)
	}
	if len(unit.Objects) != 4 {
		t.Fatalf("got %d objects", len(unit.Objects))
	}
	for _, obj := range unit.Objects {
		if !obj.ThreadLocal {
			t.Errorf("%s lacks thread storage", obj.Name)
		}
	}
	if unit.Objects[1].tentative || !unit.Objects[1].Internal || !hasObjectInitializer(unit.Objects[1]) {
		t.Error("file static thread_local definition missing")
	}
}

func TestFileThreadLocalDefinitions(t *testing.T) {
	for _, test := range []struct {
		source, diagnostic string
	}{
		{`thread_local int x; thread_local int x;`, "duplicate definition"},
		{`thread_local int x; extern thread_local int x = 1;`, "duplicate definition"},
		{`static thread_local int x = 1; static thread_local int x;`, "duplicate definition"},
		{`thread_local int x[];`, "incomplete type"},
		{`static thread_local int x[];`, "incomplete type"},
		{`struct S; thread_local struct S x;`, "incomplete type"},
	} {
		if _, err := parseUnitTest(t, test.source); err == nil || !strings.Contains(err.Error(), test.diagnostic) {
			t.Errorf("%s: got %v, want %q", test.source, err, test.diagnostic)
		}
	}
	for _, test := range []struct {
		source  string
		defined bool
	}{
		{`extern thread_local int x[]; thread_local int x[2]; extern thread_local int x[];`, true},
		{`thread_local int x[]; extern thread_local int x[2];`, true},
		{`extern thread_local int x; extern thread_local int x = 42;`, true},
		{`static thread_local int x[] = {1, 2}; extern thread_local int x[2];`, true},
		{`extern thread_local int x[]; extern thread_local int x[];`, false},
	} {
		unit, err := parseUnitTest(t, test.source)
		if err != nil {
			t.Errorf("%s: %v", test.source, err)
			continue
		}
		if len(unit.Objects) != 1 || unit.Objects[0].tentative || hasObjectInitializer(unit.Objects[0]) != test.defined {
			t.Errorf("%s: expected exactly one thread_local object with defined=%t", test.source, test.defined)
		}
	}
}
