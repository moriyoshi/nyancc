package nyancc

import "testing"

func TestIntegerConstantUnevaluatedComma(t *testing.T) {
	for _, expr := range []string{
		"1 || (1, 0)",
		"!(0 && (1, 2))",
		"1 ? 1 : (2, 3)",
		"0 ? (2, 3) : 1",
		"1 || (0 ? 1 : (2, 3))",
		"1 || (1 / 0, 3)",
	} {
		if _, err := parseUnitTest(t, "static_assert("+expr+", \"constant\");"); err != nil {
			t.Errorf("%s: %v", expr, err)
		}
	}
	for _, expr := range []string{
		"(1, 1)",
		"0 || (1, 1)",
		"1 && (1, 1)",
		"1 ? (1, 1) : 1",
		"0 ? 1 : (1, 1)",
		"1 || (x, 1)",
	} {
		if _, err := parseUnitTest(t, "int x; static_assert("+expr+", \"constant\");"); err == nil {
			t.Errorf("accepted %s", expr)
		}
	}
}
