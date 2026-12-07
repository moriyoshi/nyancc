package frontend

import "testing"

func TestFunctionDesignatorCalls(t *testing.T) {
	for _, tt := range []struct {
		source string
		direct bool
	}{
		{`int g(int x); int f(void) { return g(1); }`, true},
		{`int g(int x); int f(void) { return (g)(1); }`, true},
		{`int f(int (*p)(int)) { return p(1); }`, false},
		{`int f(int (*p)(int)) { return (*p)(1); }`, false},
		{`struct S { int (*p)(int); }; int f(struct S *s) { return s->p(1); }`, false},
	} {
		u, err := parseUnitTest(t, tt.source)
		if err != nil {
			t.Errorf("%s: %v", tt.source, err)
			continue
		}
		e := u.Declarations[len(u.Declarations)-1].Definition.Body
		if e.Op != "call" || (e.Callee != nil) != tt.direct || (e.Left == nil) != tt.direct {
			t.Errorf("%s: unexpected call %#v", tt.source, e)
		}
	}
}

func TestBareFunctionCallMarker(t *testing.T) {
	for _, tt := range []struct {
		source string
		bare   bool
	}{
		{`int g(int); int f(void) { return g(1); }`, true},
		{`int g(int); int f(void) { return (g)(1); }`, false},
		{`int g(int); int f(void) { return ((g))(1); }`, false},
		{`int f(void) { int g(int); return g(1); }`, true},
		{`int f(int (*p)(int)) { return p(1); }`, false},
		{`int g(int); int f(void) { return (*g)(1); }`, false},
		{`int g(int); int f(void) { return _Generic(1, int: g)(1); }`, false},
	} {
		unit, err := parseUnitTest(t, tt.source)
		if err != nil {
			t.Errorf("%s: %v", tt.source, err)
			continue
		}
		var e *IntExpression
		for _, decl := range unit.Declarations {
			if decl.Name == "f" && decl.Definition != nil {
				e = decl.Definition.Body
				break
			}
		}
		if e == nil {
			t.Errorf("%s: missing function body", tt.source)
			continue
		}
		if e.Op != "call" || e.DirectCall != tt.bare {
			t.Errorf("%s: directCall=%v, want %v", tt.source, e.DirectCall, tt.bare)
		}
	}
}
