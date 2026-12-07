package frontend

import (
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

func TestPresumedLocationsAndIncludes(t *testing.T) {
	files := fstest.MapFS{"src/h.h": {Data: []byte("__LINE__ __FILE__\n#line 200 \"header.c\"\n__LINE__ __FILE__\n")}}
	source := "#define LOC __LINE__ __FILE__\n#define PASS(x) x\nLOC PASS(__LINE__)\n#define N 40\n#line N \"virtual.c\"\nLOC\n#include \"h.h\"\nLOC\n"
	tokens, err := PreprocessSourceWithOptions(source, SourceOptions{Name: "src/main.c", IncludeFS: files})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, token := range tokens {
		if token.Kind != PpNewline && token.Kind != PpEOF {
			got = append(got, token.Text)
		}
	}
	want := []string{"3", "\"src/main.c\"", "3", "40", "\"virtual.c\"", "1", "\"src/h.h\"", "200", "\"header.c\"", "42", "\"virtual.c\""}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q; want %q", got, want)
	}
}

func TestLineDiagnosticsAndPredefinedMacros(t *testing.T) {
	checkPreprocessing(t, "#if defined(__LINE__) && defined(__FILE__) && defined(__has_embed) && __STDC_EMBED_FOUND__ == 1\nok\n#endif\n", []string{"ok"})
	for _, src := range []string{"#line 0\n", "#line 2147483648\n", "#line 2 bad\n", "#define __LINE__ 2\n", "#undef __FILE__\n"} {
		if _, err := PreprocessSource(src); err == nil {
			t.Errorf("accepted %q", src)
		}
	}
	_, err := PreprocessSource("#line 22 \"renamed.c\"\n#error oops\n")
	if err == nil || !strings.Contains(err.Error(), "renamed.c:22:2:") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestLineDigitSeparators(t *testing.T) {
	checkPreprocessing(t, "#line 1'234\n__LINE__\n#define N 2'147'483'647\n#line N\n__LINE__\n", []string{"1234", "2147483647"})
	for _, src := range []string{"#line 0'0\n", "#line 2'147'483'648\n", "#line 1'a\n", "#line 1''2\n"} {
		if _, err := PreprocessSource(src); err == nil {
			t.Errorf("accepted %q", src)
		}
	}
}

func TestWarningPresumedLocation(t *testing.T) {
	var warnings []string
	_, err := PreprocessSourceWithOptions("#line 70 \"virtual.c\"\n#warning hello world\n", SourceOptions{Warning: func(s string) { warnings = append(warnings, s) }})
	if err != nil || len(warnings) != 1 || !strings.Contains(warnings[0], "virtual.c:70:2: #warning hello world") {
		t.Fatalf("warnings %q, error %v", warnings, err)
	}
}

func TestResourceQueryDirectHeaderDoesNotExpand(t *testing.T) {
	files := fstest.MapFS{"DATA": {Data: []byte("x")}}
	src := "#define DATA missing\n#define Q __has_include\n#if Q(<DATA>) && __has_embed(<DATA>) == __STDC_EMBED_FOUND__\nok\n#endif\n"
	tokens, err := PreprocessSourceWithOptions(src, SourceOptions{IncludeFS: files})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, token := range tokens {
		if token.Kind != PpNewline && token.Kind != PpEOF {
			got = append(got, token.Text)
		}
	}
	if !reflect.DeepEqual(got, []string{"ok"}) {
		t.Fatalf("got %q", got)
	}
}
