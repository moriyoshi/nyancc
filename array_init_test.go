package nyancc

import "testing"

func TestArrayInitializerDiagnostics(t *testing.T) {
	for _, s := range []string{`int a[1] = {1,2};`, `int a[2] = {[2] = 1};`, `int a[2] = {[-1] = 1};`, `int *a[1] = {1};`, `int a[2]={}; int a[2]={};`} {
		if _, err := parseUnitTest(t, s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
}

func TestIncompleteArrayDeclarations(t *testing.T) {
	for _, source := range []string{
		`int a[] = {};`, `int f(void) { int a[] = {}; return 0; }`,
		`int f(void) { int a[]; return 0; }`, `static int a[];`,
		`int a[2]; int a[] = {1,2,3};`, `int a[][2] = {};`,
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %q", source)
		}
	}
	for _, source := range []string{
		`extern int a[];`, `int a[3]; extern int a[];`,
		`extern int a[]; int a[3];`, `int a[3]; int a[] = {1};`,
		`typedef int A[]; extern A a;`,
	} {
		if _, err := parseUnitTest(t, source); err != nil {
			t.Errorf("%q: %v", source, err)
		}
	}
}

func TestAggregateInitializerBracesAndRecordValues(t *testing.T) {
	for _, source := range []string{
		`int a[2][2] = {{1,2,3}, 4};`,
		`struct S { int a[2]; int b; } s = {{1,2,3}, 4};`,
		`union U { int a; int b; } u = {1, 2};`,
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %q", source)
		}
	}
	_, err := parseUnitTest(t, `struct S { int a; int b; }; struct T { struct S s; int x; }; int f(void) { struct S s = {1,2}; struct T t = {s,3}; return t.s.b; }`)
	if err != nil {
		t.Fatal(err)
	}
}

func TestOverriddenStaticInitializerMustBeConstant(t *testing.T) {
	for _, source := range []string{
		`int f(void); int a[1] = { f(), [0] = 1 };`,
		`int f(void); struct S { int a; } s = { .a = f(), .a = 1 };`,
		`int f(void); union U { int a; int b; } u = { .a = f(), .b = 1 };`,
		`int f(void) { static int a[1] = { f(), [0] = 1 }; return a[0]; }`,
		`int f(void); _Thread_local int a[1] = { f(), [0] = 1 };`,
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted nonconstant overridden static initializer: %s", source)
		}
	}
	for _, source := range []string{
		`int a[1] = { 2, [0] = 1 };`,
		`int f(void); int g(void) { int a[1] = { f(), [0] = 1 }; return a[0]; }`,
	} {
		if _, err := parseUnitTest(t, source); err != nil {
			t.Errorf("rejected valid overridden initializer %s: %v", source, err)
		}
	}
}
