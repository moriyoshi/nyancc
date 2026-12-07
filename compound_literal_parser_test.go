package nyancc

import "testing"

func TestCompoundLiteralDiagnostics(t *testing.T) {
	for _, source := range []string{
		`int f(void) { return (void){1}; }`,
		`int f(int x) { return (constexpr int){x}; }`,
		`int f(void) { return (thread_local int){1}; }`,
		`int f(void) { return *(&(register int){1}); }`,
		`int f(void) { return ++(const int){1}; }`,
		`int f(void) { return sizeof (int[]){ }; }`,
		`int f(void) { return (int inline){42}; }`,
		`int f(void) { return (int _Noreturn)42; }`,
		`int f(void) { return sizeof (int inline); }`,
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
}
