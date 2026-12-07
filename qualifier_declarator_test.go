package nyancc

import "testing"

func TestQualifierParameterCompatibility(t *testing.T) {
	for _, src := range []string{
		`int f(int *const p); int f(int *p);`,
		`int f(const int p); int f(int p);`,
		`int f(const int a[2]); int f(const int *a);`,
	} {
		if _, err := parseUnitTest(t, src); err != nil {
			t.Errorf("%s: %v", src, err)
		}
	}
	if _, err := parseUnitTest(t, `int f(int p); int f(const int p) { p = 1; return p; }`); err == nil {
		t.Error("accepted assignment to const definition parameter")
	}
	if _, err := parseUnitTest(t, `int f(const int *p); int f(int *p);`); err == nil {
		t.Error("accepted different pointed-to qualifiers")
	}
}

func TestInvalidQualifiers(t *testing.T) {
	for _, src := range []string{`restrict int x;`} {
		if _, err := parseUnitTest(t, src); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
}

func TestParameterArrayStaticQualifierOrder(t *testing.T) {
	for _, src := range []string{
		`int f(int a[static const restrict 3]);`,
		`int f(int a[const restrict static 3]);`,
		`int f(int a[static 3]);`,
		`int f(int a[const restrict 3]);`,
	} {
		if _, err := parseUnitTest(t, src); err != nil {
			t.Errorf("rejected %s: %v", src, err)
		}
	}
	for _, src := range []string{
		`int f(int a[const static restrict 3]);`,
		`int f(int a[restrict static restrict 3]);`,
	} {
		if _, err := parseUnitTest(t, src); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
}
