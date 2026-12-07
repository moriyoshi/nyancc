package frontend

import (
	"strings"
	"testing"
)

func TestPPCondition(t *testing.T) {
	tests := []struct {
		expr string
		want bool
		fail bool
	}{
		{"1 + 2 * 3 == 7", true, false},
		{"0xffffffff > -1", true, false},
		{"0xffffffffffffffff > -1", false, false},
		{"1 ? -1 : 0U", true, false},
		{"(1 ? -1 : 0U) > 0", true, false},
		{"0 && (1 / 0)", false, false},
		{"1 || (1 / 0)", true, false},
		{"1 ? 3 : 1 / 0", true, false},
		{"0 ? 1 / 0 : 3", true, false},
		{"true && !false && !unknown", true, false},
		{"'a' == 97", true, false},
		{"'\\7' == 7 && '\\x{41}' == 65", true, false},
		{"'ab' == 0x6162", true, false},
		{"u'\\u03b1' == 0x3b1", true, false},
		{"u8'\\u03b1'", false, true},
		{"1 / 0", false, true},
		{"1 << 64", false, true},
		{"9223372036854775807 + 1", false, true},
		{"(-9223372036854775807 - 1) + -1", false, true},
		{"(-9223372036854775807 - 1) - 1", false, true},
		{"9223372036854775807 - -1", false, true},
		{"3037000500 * 3037000500", false, true},
		{"(-9223372036854775807 - 1) * -1", false, true},
		{"-1 * (-9223372036854775807 - 1)", false, true},
		{"-(-9223372036854775807 - 1)", false, true},
		{"1 << 63", false, true},
		{"-1 << 0", false, true},
		{"(1 << 62) > 0", true, false},
		{"(-9223372036854775807 - 1) * 1 < 0", true, false},
		{"(18446744073709551615U + 1) == 0", true, false},
		{"(0U - 1) == 18446744073709551615U", true, false},
		{"(18446744073709551615U * 2) == 18446744073709551614U", true, false},
		{"(-1U << 1) == 18446744073709551614U", true, false},
		{"0 && (9223372036854775807 + 1)", false, false},
		{"1 || (-(-9223372036854775807 - 1))", true, false},
		{"1 ? 1 : (1 << 63)", true, false},
		{"0 ? (3037000500 * 3037000500) : 1", true, false},
		{"1 || (1, 0)", true, false},
		{"0 ? 1, 2 : 1", true, false},
		{"(1 ? -1 : (1, 0U)) > 0", true, false},
		{"0 && (1, 2, 3)", false, false},
		{"(1, 2)", false, true},
		{"1 ? 1, 2 : 0", false, true},
		{"1, 2", false, true},
		{"1 +", false, true},
		{"1 2", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.expr, func(t *testing.T) {
			tokens, err := LexSource(tt.expr + "\n")
			if err != nil {
				t.Fatal(err)
			}
			got, err := evaluatePPCondition(tokens[:len(tokens)-2], TargetFor("amd64"), SourcePosition{})
			if (err != nil) != tt.fail || err == nil && got != tt.want {
				t.Fatalf("got %v, %v; want %v, error=%v", got, err, tt.want, tt.fail)
			}
		})
	}
}

func TestPPConditionOverflowInConditionalGroups(t *testing.T) {
	const overflow = "9223372036854775807 + 1"
	for _, source := range []string{
		"#if " + overflow + "\n#endif\n",
		"#if 0\n#elif " + overflow + "\n#endif\n",
	} {
		if _, err := PreprocessSource(source); err == nil {
			t.Errorf("expected overflow diagnostic for %q", source)
		}
	}
	for _, source := range []string{
		"#if 1\n#elif " + overflow + "\n#endif\n",
		"#if 0\n#if " + overflow + "\n#endif\n#endif\n",
	} {
		if _, err := PreprocessSource(source); err != nil {
			t.Errorf("unexpected diagnostic for %q: %v", source, err)
		}
	}
}

func TestPPConditionOperatorDiagnosticPosition(t *testing.T) {
	tokens, err := LexSource("1 / 0\n")
	if err != nil {
		t.Fatal(err)
	}
	_, err = evaluatePPCondition(tokens[:len(tokens)-2], TargetFor("amd64"), SourcePosition{})
	if err == nil || !strings.HasPrefix(err.Error(), "1:3:") {
		t.Fatalf("division diagnostic = %v, want operator position 1:3", err)
	}
}
