package frontend

import (
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

func TestStandardPredefinedMacros(t *testing.T) {
	checkPreprocessing(t, "#if __STDC__ == 1 && __STDC_HOSTED__ == 0 && __STDC_VERSION__ == 202311L && __STDC_UTF_16__ == 1 && __STDC_UTF_32__ == 1 && defined(__DATE__) && defined(__TIME__)\nok\n#endif\n", []string{"ok"})
	files := fstest.MapFS{"header.h": {Data: []byte("__DATE__ __TIME__\n")}}
	tokens, err := PreprocessSourceWithOptions("__DATE__ __TIME__\n#include \"header.h\"\n__DATE__ __TIME__\n", SourceOptions{IncludeFS: files})
	if err != nil {
		t.Fatal(err)
	}
	var values []string
	for _, tok := range tokens {
		if tok.Kind == ppString {
			values = append(values, tok.Text)
		}
	}
	if len(values) != 6 || values[0] != values[2] || values[0] != values[4] || values[1] != values[3] || values[1] != values[5] {
		t.Fatalf("unstable date/time: %q", values)
	}
	if !regexp.MustCompile(`^"[A-Z][a-z]{2} [ 0-9][0-9] [0-9]{4}"$`).MatchString(values[0]) || !regexp.MustCompile(`^"[0-9]{2}:[0-9]{2}:[0-9]{2}"$`).MatchString(values[1]) {
		t.Fatalf("invalid date/time: %q", values)
	}
	for _, name := range []string{"__DATE__", "__TIME__", "__STDC__", "__STDC_VERSION__", "__STDC_HOSTED__", "__STDC_UTF_16__", "__STDC_UTF_32__"} {
		if _, err := PreprocessSource("#undef " + name + "\n"); err == nil {
			t.Errorf("allowed undefining %s", name)
		}
	}
}

func TestPragmaOperator(t *testing.T) {
	checkPreprocessing(t, "#pragma unknown whatever\n#pragma STDC FP_CONTRACT OFF\n#define DO(x) _Pragma(#x)\none DO(unknown \"abc\") two _Pragma(\"STDC FP_CONTRACT DEFAULT\") three _Pragma(\"STDC FP_CONTRACT ON\") four\n", []string{"one", "two", "three", "four"})
	for _, tc := range []struct{ source, diagnostic string }{
		{"_Pragma(42)\n", "_Pragma requires"},
		{"#pragma STDC FP_CONTRACT MAYBE\n", "invalid STDC pragma"},
	} {
		if _, err := PreprocessSource(tc.source); err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
			t.Errorf("%q: got %v", tc.source, err)
		}
	}
}

func TestReservedPredefinedMacroNames(t *testing.T) {
	for _, name := range []string{
		"defined", "__STDC_ISO_10646__", "__STDC_MB_MIGHT_NEQ_WC__",
		"__STDC_ANALYZABLE__", "__STDC_IEC_60559_BFP__", "__STDC_IEC_559__",
		"__STDC_IEC_60559_DFP__", "__STDC_IEC_60559_COMPLEX__", "__STDC_IEC_60559_TYPES__",
		"__STDC_IEC_559_COMPLEX__", "__STDC_LIB_EXT1__", "__STDC_NO_ATOMICS__",
		"__STDC_NO_COMPLEX__", "__STDC_NO_THREADS__", "__STDC_NO_VLA__",
	} {
		for _, directive := range []string{"define", "undef"} {
			source := "#" + directive + " " + name + "\n"
			if _, err := PreprocessSource(source); err == nil {
				t.Errorf("accepted %q", source)
			}
		}
	}
	checkPreprocessing(t, "#if defined(__STDC_NO_VLA__) || defined(__STDC_ISO_10646__)\n#error unexpectedly defined\n#endif\nok\n", []string{"ok"})
}
