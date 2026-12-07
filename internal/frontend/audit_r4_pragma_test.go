package frontend

import (
	"strings"
	"testing"
	"testing/fstest"
)

// #pragma once (a widespread extension; 6.10.8 leaves unrecognised pragmas
// implementation-defined) skips later inclusions of the same file, whether it
// is written as a directive or produced by _Pragma in a macro.
func TestAuditR4PragmaOnce(t *testing.T) {
	files := fstest.MapFS{
		"a.h":     {Data: []byte("#pragma once\nint a_decl;\n")},
		"b.h":     {Data: []byte("#include \"a.h\"\n#include \"a.h\"\nint b_decl;\n")},
		"c.h":     {Data: []byte("#define KEEP _Pragma(\"once\") int c_decl;\nKEEP\n")},
		"d.h":     {Data: []byte("int d_decl;\n")},
		"sub/e.h": {Data: []byte("#pragma once\nint e_decl;\n")},
		"sub/f.h": {Data: []byte("#include \"e.h\"\n")},
	}
	got := strings.Join(a6xTexts(t, "#include \"a.h\"\n#include \"b.h\"\n#include \"a.h\"\n#include \"c.h\"\n#include \"c.h\"\n#include \"d.h\"\n#include \"d.h\"\n#include \"sub/e.h\"\n#include \"sub/f.h\"\n", SourceOptions{IncludeFS: files}), " ")
	for _, want := range []string{"a_decl", "b_decl", "c_decl", "d_decl", "e_decl"} {
		n := strings.Count(got, want)
		if want == "d_decl" {
			if n != 2 {
				t.Errorf("%s appears %d times, want 2 (no pragma once)", want, n)
			}
		} else if n != 1 {
			t.Errorf("%s appears %d times, want 1: %s", want, n, got)
		}
	}
}

// The standard pragma FENV_DEC_ROUND is well formed even though there are no
// decimal floating types for it to affect.
func TestAuditR4PragmaStandardForms(t *testing.T) {
	for _, source := range []string{
		"#pragma STDC FENV_DEC_ROUND FE_DEC_DOWNWARD\n",
		"_Pragma(\"STDC FENV_DEC_ROUND FE_DEC_DYNAMIC\")\n",
		"#pragma foo <stdio.h> \"x.h\" it's\n#pragma\n#pragma pack(bogus)\n#pragma pack(push, 3)\n",
	} {
		if _, err := PreprocessSourceWithOptions(source, SourceOptions{Warning: func(string) {}}); err != nil {
			t.Errorf("%q: %v", source, err)
		}
	}
	for _, source := range []string{
		"#pragma STDC FENV_DEC_ROUND FE_UP\n",
		"#pragma STDC UNKNOWN ON\n",
	} {
		if _, err := PreprocessSourceWithOptions(source, SourceOptions{}); err == nil {
			t.Errorf("%q: accepted", source)
		}
	}
}

// Every standard attribute reports 202311L (N3220 6.7.13.2 to 6.7.13.8).
func TestAuditR4HasCAttributeValues(t *testing.T) {
	src := "#if "
	for i, a := range []string{"deprecated", "fallthrough", "maybe_unused", "nodiscard", "noreturn", "_Noreturn", "reproducible", "unsequenced", "__nodiscard__"} {
		if i > 0 {
			src += " && "
		}
		src += "__has_c_attribute(" + a + ") == 202311L"
	}
	src += " && __has_c_attribute(vendor::x) == 0 && __has_c_attribute(bogus) == 0\nint ok;\n#else\nint bad;\n#endif\n"
	got := strings.Join(a6xTexts(t, src, SourceOptions{}), " ")
	if got != "int ok ;" {
		t.Errorf("got %q", got)
	}
}
