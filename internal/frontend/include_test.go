package frontend

import (
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

func TestIncludes(t *testing.T) {
	files := fstest.MapFS{
		"src/local.h":  {Data: []byte("#ifndef LOCAL_H\n#define LOCAL_H\n#define SHARED 17\n#include \"local.h\"\nlocal\n#endif\n")},
		"inc/local.h":  {Data: []byte("wrong\n")},
		"inc/system.h": {Data: []byte("#if SHARED == 17\nsystem\n#endif\n")},
		"root.h":       {Data: []byte("root\n")},
	}
	source := "#define HEADER <system.h>\n#include \"local.h\"\n#include HEADER\n#include <root.h>\nSHARED\n#if 0\n#include \"missing.h\"\n#endif\n"
	tokens, err := PreprocessSourceWithOptions(source, SourceOptions{Name: "src/main.c", IncludeFS: files, IncludePaths: []string{"inc"}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, token := range tokens {
		if token.Kind != PpNewline && token.Kind != PpEOF {
			got = append(got, token.Text)
		}
	}
	if want := []string{"local", "system", "root", "17"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestIncludeDiagnostics(t *testing.T) {
	files := fstest.MapFS{
		"bad.h":       {Data: []byte("#if 1\n")},
		"recursive.h": {Data: []byte("#include \"recursive.h\"\n")},
	}
	cases := []struct{ source, message string }{
		{"#include \"missing.h\"\n", "not found"},
		{"#include \"../bad.h\"\n", "leaves the include root"},
		{"#include </bad.h>\n", "invalid #include path"},
		{"#include \"bad.h\" trailing\n", "expected one header name"},
		{"#include \"bad.h\"\n", "in included file \"bad.h\""},
		{"#include \"recursive.h\"\n", "maximum #include depth"},
	}
	for _, tc := range cases {
		_, err := PreprocessSourceWithOptions(tc.source, SourceOptions{IncludeFS: files})
		if err == nil || !strings.Contains(err.Error(), tc.message) {
			t.Errorf("preprocessSourceWithOptions(%q) error = %v, want %q", tc.source, err, tc.message)
		}
	}
}

// "../x.h" is allowed while the resolved path stays inside the include root
// that holds the including file, and rejected with a clear error otherwise.
func TestIncludeParentPaths(t *testing.T) {
	files := fstest.MapFS{
		"src/main.c":        {Data: []byte("")},
		"src/up.h":          {Data: []byte("up\n")},
		"src/sub/inner.h":   {Data: []byte("#include \"../up.h\"\ninner\n#include \"./sibling.h\"\n")},
		"src/sub/sibling.h": {Data: []byte("sibling\n")},
		"inc/a/b.h":         {Data: []byte("#include \"../c.h\"\nb\n")},
		"inc/c.h":           {Data: []byte("c\n")},
		"inc/a/escape.h":    {Data: []byte("#include \"../../outside.h\"\n")},
		"outside.h":         {Data: []byte("outside\n")},
	}
	run := func(source string) (string, error) {
		tokens, err := PreprocessSourceWithOptions(source, SourceOptions{Name: "src/main.c", IncludeFS: files, IncludePaths: []string{"inc"}})
		var got []string
		for _, token := range tokens {
			if token.Kind != PpNewline && token.Kind != PpEOF {
				got = append(got, token.Text)
			}
		}
		return strings.Join(got, " "), err
	}
	if got, err := run("#include \"sub/inner.h\"\n#include <a/b.h>\n#include \"sub/../up.h\"\n"); err != nil || got != "up inner sibling c b up" {
		t.Errorf("got %q, %v", got, err)
	}
	for _, tc := range []struct{ source, message string }{
		{"#include \"../outside.h\"\n", "leaves the include root \"src\""},
		{"#include <a/escape.h>\n", "leaves the include root \"inc\""},
		{"#include \"..\"\n", "invalid #include path"},
		{"#include \"/etc/passwd\"\n", "invalid #include path"},
	} {
		if _, err := run(tc.source); err == nil || !strings.Contains(err.Error(), tc.message) {
			t.Errorf("%q: error = %v, want %q", tc.source, err, tc.message)
		}
	}
}
