package nyancc

import "testing"

func TestInvalidAlignedRecordMembers(t *testing.T) {
	for _, source := range []string{
		"struct S { alignas(0) int x:1; };",
		"struct S { alignas(2) int x; };",
		"struct S { alignas(3) int x; };",
		"struct S { alignas(128) int x; };",
		"struct S { alignas(void) int x; };",
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
}
