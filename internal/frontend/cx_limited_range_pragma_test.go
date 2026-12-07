package frontend

import (
	"strings"
	"testing"
)

func TestCXLimitedRangePragma(t *testing.T) {
	checkPreprocessing(t, `
#pragma STDC CX_LIMITED_RANGE ON
one _Pragma("STDC CX_LIMITED_RANGE OFF") two
#pragma STDC CX_LIMITED_RANGE DEFAULT
three
`, []string{"one", "two", "three"})
	if _, err := PreprocessSource("#pragma STDC CX_LIMITED_RANGE MAYBE\n"); err == nil || !strings.Contains(err.Error(), "invalid STDC pragma") {
		t.Fatalf("invalid CX_LIMITED_RANGE: %v", err)
	}
}
