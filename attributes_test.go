package nyancc

import "testing"

func TestDeclaratorAttributes(t *testing.T) {
	for _, src := range []string{
		`int x [[maybe_unused]];`,
		`int f [[nodiscard]](int);`,
		`int f(int) [[unsequenced]];`,
		`int * [[vendor::anything({[1]})]] x;`,
		`int f([[maybe_unused]] int x);`,
	} {
		if _, err := parseUnitTest(t, src); err != nil {
			t.Errorf("%s: %v", src, err)
		}
	}
	for _, src := range []string{
		`int x [[nodiscard]];`,
		`int f(int) [[maybe_unused]];`,
		`int * [[maybe_unused]] x;`,
		`int f([[fallthrough]] int x);`,
	} {
		if _, err := parseUnitTest(t, src); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
}

func TestEnumAttributes(t *testing.T) {
	for _, src := range []string{
		`enum [[nodiscard]] E { A [[deprecated("old")]], B [[maybe_unused]] };`,
		`enum [[vendor::custom([1])]] E { A };`,
	} {
		if _, err := parseUnitTest(t, src); err != nil {
			t.Errorf("%s: %v", src, err)
		}
	}
	for _, src := range []string{
		`enum E { A [[nodiscard]] };`,
		`enum [[nodiscard]] E : int;`,
	} {
		if _, err := parseUnitTest(t, src); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
}

func TestAttributedStatements(t *testing.T) {
	for _, src := range []string{
		`int f(int x) { [[vendor::hint]] x++; return x; }`,
		`int f(int x) { [[vendor::hint]] if (x) [[vendor::hint]] return 1; return 0; }`,
		`int f(int x) { while (x) [[vendor::hint]] { [[vendor::hint]] x--; } return x; }`,
		`int f(void) { [[maybe_unused]] int x = 2; [[]]; return x; }`,
	} {
		if _, err := parseUnitTest(t, src); err != nil {
			t.Errorf("%s: %v", src, err)
		}
	}
	for _, src := range []string{
		`int f(void) { [[maybe_unused]] return 1; }`,
		`int f(void) { if (1) [[vendor::hint]] ; return 0; }`,
	} {
		if _, err := parseUnitTest(t, src); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
}
