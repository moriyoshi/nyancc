package frontend

import (
	"reflect"
	"strings"
	"testing"
)

func TestPreprocessingDiagnostics(t *testing.T) {
	cases := []struct {
		source, message string
	}{
		{"#define F(x, x) x\n", "duplicate macro parameter"},
		{"#define F(x) x\nF(1, 2)\n", "expects 1 arguments"},
		{"#define F(x) x\nF(1\n", "unterminated invocation"},
		{"#define F(x) #q\n", "expected a macro parameter"},
		{"#define P(x,y) x##y\nP(+,*)\n", "invalid preprocessing token"},
		{"#define P(x) ## x\n", "cannot begin or end"},
		{"#define A 1\n#define A 2\n", "incompatible redefinition"},
		{"#error bad input\n", "#error bad input"},
	}
	for _, tc := range cases {
		_, err := PreprocessSource(tc.source)
		if err == nil || !strings.Contains(err.Error(), tc.message) {
			t.Errorf("preprocessSource(%q) error = %v, want %q", tc.source, err, tc.message)
		}
	}
}

func checkPreprocessing(t *testing.T, source string, want []string) {
	t.Helper()
	tokens, err := PreprocessSource(source)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, token := range tokens {
		if token.Kind != PpNewline && token.Kind != PpEOF {
			got = append(got, token.Text)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("preprocessing tokens = %q, want %q", got, want)
	}
}
