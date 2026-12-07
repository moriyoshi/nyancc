package frontend

import (
	"strings"
	"testing"
)

func TestQualifiedParametersAcrossTranslationUnits(t *testing.T) {
	a, err := parseUnitTest(t, `int read_value(const int * restrict p, const int x);`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		source     string
		compatible bool
	}{
		{`int read_value(const int *p, int x) { return *p + x; }`, true},
		{`int read_value(int *p, int x) { return *p + x; }`, false},
	} {
		b, err := parseUnitTest(t, tc.source)
		if err != nil {
			t.Fatal(err)
		}
		_, err = LinkIntTranslationUnits([]*IntTranslationUnit{a, b})
		if tc.compatible && err != nil || !tc.compatible && (err == nil || !strings.Contains(err.Error(), "conflicting types")) {
			t.Errorf("link %q: %v", tc.source, err)
		}
	}
}
