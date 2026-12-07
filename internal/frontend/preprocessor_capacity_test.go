package frontend

import (
	"fmt"
	"strings"
	"testing"
	"testing/fstest"
)

func TestPreprocessorTranslationCapacities(t *testing.T) {
	t.Run("conditional nesting", func(t *testing.T) {
		checkPreprocessing(t, strings.Repeat("#if 1\n", 63)+"ok\n"+strings.Repeat("#endif\n", 63), []string{"ok"})
	})
	t.Run("include nesting", func(t *testing.T) {
		files := fstest.MapFS{}
		for i := 0; i < 15; i++ {
			body := "ok\n"
			if i < 14 {
				body = fmt.Sprintf("#include \"h%d.h\"\n", i+1)
			}
			files[fmt.Sprintf("h%d.h", i)] = &fstest.MapFile{Data: []byte(body)}
		}
		tokens, err := PreprocessSourceWithOptions("#include \"h0.h\"\n", SourceOptions{IncludeFS: files})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, token := range tokens {
			if token.Text == "ok" {
				found = true
			}
		}
		if !found {
			t.Fatal("missing token from deepest include")
		}
	})
	t.Run("macro parameters and arguments", func(t *testing.T) {
		var params, args []string
		for i := 0; i < 127; i++ {
			params = append(params, fmt.Sprintf("p%d", i))
			args = append(args, fmt.Sprint(i))
		}
		source := "#define F(" + strings.Join(params, ",") + ") p0 p63 p126\nF(" + strings.Join(args, ",") + ")\n"
		checkPreprocessing(t, source, []string{"0", "63", "126"})
	})
	t.Run("4095 macros and 63 significant characters", func(t *testing.T) {
		var source strings.Builder
		for i := 0; i < 4095; i++ {
			fmt.Fprintf(&source, "#define %s%04d %d\n", strings.Repeat("a", 59), i, i)
		}
		fmt.Fprintf(&source, "%s0000 %s4094\n", strings.Repeat("a", 59), strings.Repeat("a", 59))
		checkPreprocessing(t, source.String(), []string{"0", "4094"})
	})
	t.Run("logical source line and string", func(t *testing.T) {
		text := strings.Repeat("x", 4095)
		checkPreprocessing(t, "\""+text+"\"\n", []string{"\"" + text + "\""})
		checkPreprocessing(t, strings.Repeat(" ", 4093)+"ok\n", []string{"ok"})
	})
}

func TestResourceQueryMacroExpandedHeaderParentheses(t *testing.T) {
	files := fstest.MapFS{
		"a)b.h": &fstest.MapFile{Data: []byte("x")},
		"a(b.h": &fstest.MapFile{Data: []byte("x")},
	}
	for _, name := range []string{"a)b.h", "a(b.h"} {
		t.Run(name, func(t *testing.T) {
			source := "#define H <" + name + ">\n#if __has_include(H) && __has_embed(H) == 1\nok\n#endif\n"
			tokens, err := PreprocessSourceWithOptions(source, SourceOptions{IncludeFS: files})
			if err != nil {
				t.Fatal(err)
			}
			for _, token := range tokens {
				if token.Text == "ok" {
					return
				}
			}
			t.Fatal("resource query did not find the header")
		})
	}
}
