package frontend

import (
	"strings"
	"testing"
)

// ppText preprocesses source for arch and joins the token spellings.
func ppTextFor(t *testing.T, source string, options SourceOptions, arch string) string {
	t.Helper()
	tokens, err := PreprocessSourceForTarget(source, options, TargetFor(arch))
	if err != nil {
		t.Fatalf("%v\nsource:\n%s", err, source)
	}
	var words []string
	for _, tok := range tokens {
		if tok.Kind != PpNewline && tok.Kind != PpEOF {
			words = append(words, tok.Text)
		}
	}
	return strings.Join(words, " ")
}

var allTargets = []string{"arm64", "amd64", "386", "riscv64", "loong64", "ppc64le"}

func TestPlatformMacrosPerTarget(t *testing.T) {
	type row struct {
		defined   []string
		undefined []string
		values    map[string]string
	}
	lp64 := map[string]string{"__LP64__": "1", "_LP64": "1", "__SIZEOF_LONG__": "8", "__SIZEOF_POINTER__": "8", "__SIZEOF_SIZE_T__": "8",
		"__SIZEOF_PTRDIFF_T__": "8", "__SIZE_TYPE__": "unsigned long", "__INT64_TYPE__": "long", "__UINT64_TYPE__": "unsigned long"}
	merge := func(extra map[string]string) map[string]string {
		m := map[string]string{}
		for k, v := range lp64 {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	rows := map[string]row{
		"arm64": {[]string{"__aarch64__", "__CHAR_UNSIGNED__"}, []string{"__x86_64__", "__i386__", "__riscv", "__powerpc64__", "__loongarch__"},
			merge(map[string]string{"__WCHAR_TYPE__": "unsigned int", "__WCHAR_MAX__": "4294967295U", "__SIZEOF_LONG_DOUBLE__": "16"})},
		"amd64": {[]string{"__x86_64__", "__x86_64", "__amd64__", "__amd64"}, []string{"__aarch64__", "__CHAR_UNSIGNED__", "__ILP32__"},
			merge(map[string]string{"__WCHAR_TYPE__": "int", "__WCHAR_MAX__": "2147483647"})},
		"386": {[]string{"__i386__", "__i386", "__ILP32__", "_ILP32"}, []string{"__x86_64__", "__LP64__", "_LP64", "__CHAR_UNSIGNED__"},
			map[string]string{"__SIZEOF_POINTER__": "4", "__SIZEOF_LONG__": "4", "__SIZEOF_SIZE_T__": "4", "__SIZE_TYPE__": "unsigned int", "__SIZEOF_INT__": "4",
				"__INT64_TYPE__": "long long", "__UINT64_TYPE__": "unsigned long long", "__INTMAX_TYPE__": "long long", "__INTPTR_TYPE__": "int", "__UINTPTR_TYPE__": "unsigned int",
				"__LONG_MAX__": "2147483647L", "__SIZE_MAX__": "4294967295U", "__PTRDIFF_MAX__": "2147483647", "__SIZEOF_LONG_DOUBLE__": "12", "__SIZEOF_PTRDIFF_T__": "4", "__WCHAR_TYPE__": "long", "__WCHAR_MAX__": "2147483647L"}},
		"riscv64": {[]string{"__riscv", "__CHAR_UNSIGNED__"}, []string{"__aarch64__", "__riscv32"}, merge(map[string]string{"__riscv_xlen": "64"})},
		"loong64": {[]string{"__loongarch__", "__loongarch_lp64"}, []string{"__aarch64__", "__CHAR_UNSIGNED__"}, merge(map[string]string{"__loongarch_grlen": "64"})},
		"ppc64le": {[]string{"__powerpc64__", "__PPC64__", "__ppc64__", "_ARCH_PPC64", "__CHAR_UNSIGNED__"}, []string{"__aarch64__", "__x86_64__"}, merge(map[string]string{"_CALL_ELF": "2"})},
	}
	common := map[string]string{
		"__CHAR_BIT__": "8", "__SIZEOF_SHORT__": "2", "__SIZEOF_INT__": "4", "__SIZEOF_LONG_LONG__": "8", "__SIZEOF_FLOAT__": "4",
		"__SIZEOF_DOUBLE__": "8", "__SIZEOF_WCHAR_T__": "4", "__BYTE_ORDER__": "1234", "__ORDER_LITTLE_ENDIAN__": "1234",
		"__ORDER_BIG_ENDIAN__": "4321", "__INT32_TYPE__": "int", "__INT_MAX__": "2147483647",
	}
	osMacros := []string{"__linux__", "__linux", "__gnu_linux__", "__unix__", "__unix", "__ELF__"}
	for _, arch := range allTargets {
		t.Run(arch, func(t *testing.T) {
			want := rows[arch]
			names := append(append([]string{}, osMacros...), want.defined...)
			for _, name := range names {
				if got := ppTextFor(t, "#ifdef "+name+"\n"+name+"\n#endif\n", SourceOptions{}, arch); got != "1" {
					t.Errorf("%s: want 1, got %q", name, got)
				}
			}
			for _, name := range append([]string{"linux", "unix", "i386", "__GNUC__", "__STDC_ISO_10646__"}, want.undefined...) {
				if got := ppTextFor(t, "#ifdef "+name+"\nyes\n#endif\n", SourceOptions{}, arch); got != "" {
					t.Errorf("%s must not be defined on %s", name, arch)
				}
			}
			for name, value := range common {
				if got := ppTextFor(t, name+"\n", SourceOptions{}, arch); got != value {
					t.Errorf("%s = %q, want %q", name, got, value)
				}
			}
			for name, value := range want.values {
				if got := ppTextFor(t, name+"\n", SourceOptions{}, arch); got != value {
					t.Errorf("%s = %q, want %q", name, got, value)
				}
			}
			wantLD := map[string]string{"arm64": "16", "amd64": "16", "386": "12"}[arch]
			if got := ppTextFor(t, "#ifdef __SIZEOF_LONG_DOUBLE__\n__SIZEOF_LONG_DOUBLE__\n#endif\n", SourceOptions{}, arch); got != wantLD {
				t.Errorf("__SIZEOF_LONG_DOUBLE__ = %q", got)
			}
			// Hosted or freestanding makes no difference; -undef removes them all.
			if got := ppTextFor(t, "__linux__ __STDC_HOSTED__\n", SourceOptions{Hosted: true}, arch); got != "1 1" {
				t.Errorf("hosted: %q", got)
			}
			if got := ppTextFor(t, "__linux__ __STDC_HOSTED__\n", SourceOptions{}, arch); got != "1 0" {
				t.Errorf("freestanding: %q", got)
			}
			if got := ppTextFor(t, "#if defined(__linux__) || defined(__SIZEOF_INT__) || defined(__BYTE_ORDER__)\nyes\n#endif\n__STDC_VERSION__\n", SourceOptions{NoPlatformMacros: true}, arch); got != "202311L" {
				t.Errorf("-undef: %q", got)
			}
		})
	}
}

func TestMacroOptions(t *testing.T) {
	arch := "arm64"
	run := func(source string, macros ...MacroOption) string {
		return ppTextFor(t, source, SourceOptions{Macros: macros}, arch)
	}
	for _, tc := range []struct {
		name, source string
		macros       []MacroOption
		want         string
	}{
		{"bare", "A\n", []MacroOption{DefineMacro("A")}, "1"},
		{"value", "A\n", []MacroOption{DefineMacro("A=hello world")}, "hello world"},
		{"empty value", "[A]\n", []MacroOption{DefineMacro("A=")}, "[ ]"},
		{"expression", "A\n", []MacroOption{DefineMacro("A=(1 + 2) * 3")}, "( 1 + 2 ) * 3"},
		{"function-like", "F(4) F(F(1))\n", []MacroOption{DefineMacro("F(x)=x+1")}, "4 + 1 1 + 1 + 1"},
		{"function-like two params", "ADD(1, 2)\n", []MacroOption{DefineMacro("ADD(a,b)=a+b")}, "1 + 2"},
		{"variadic", "V(1, 2)\n", []MacroOption{DefineMacro("V(...)=__VA_ARGS__")}, "1 , 2"},
		{"later define wins", "A\n", []MacroOption{DefineMacro("A=1"), DefineMacro("A=2")}, "2"},
		{"define then undef", "A\n", []MacroOption{DefineMacro("A=1"), UndefineMacro("A")}, "A"},
		{"undef then define", "A\n", []MacroOption{UndefineMacro("A"), DefineMacro("A=3")}, "3"},
		{"undef of undefined", "A\n", []MacroOption{UndefineMacro("A")}, "A"},
		{"undef predefined platform macro", "#ifdef __linux__\nyes\n#else\nno\n#endif\n", []MacroOption{UndefineMacro("__linux__")}, "no"},
		{"redefine platform macro", "__linux__ __SIZEOF_INT__\n", []MacroOption{DefineMacro("__linux__=2"), DefineMacro("__SIZEOF_INT__=9")}, "2 9"},
		{"define sees earlier define", "B\n", []MacroOption{DefineMacro("A=7"), DefineMacro("B=A")}, "7"},
		{"source can undef", "#undef A\nA\n", []MacroOption{DefineMacro("A=1")}, "A"},
		{"source can redefine identically", "#define A 1\nA\n", []MacroOption{DefineMacro("A")}, "1"},
		{"keyword name", "int\n", []MacroOption{DefineMacro("int=long")}, "long"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := run(tc.source, tc.macros...); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
	// The source's incompatible redefinition is still an error.
	if _, err := PreprocessSourceForTarget("#define A 2\n", SourceOptions{Macros: []MacroOption{DefineMacro("A=1")}}, TargetFor(arch)); err == nil {
		t.Error("incompatible #define of a -D macro was accepted")
	}
}

func TestMacroOptionErrors(t *testing.T) {
	for _, tc := range []struct {
		option MacroOption
		want   string
	}{
		{DefineMacro(""), "invalid macro name"},
		{DefineMacro("=1"), "invalid macro name"},
		{DefineMacro("1A"), "invalid macro name"},
		{DefineMacro("A-B"), "invalid macro name"},
		{DefineMacro("A B"), "invalid macro name"},
		{DefineMacro("A\nB"), "line break"},
		{DefineMacro("F(x"), "-DF(x"},
		{DefineMacro("F(x,x)=x"), "-DF(x,x)"},
		{DefineMacro("F()=__VA_ARGS__"), "__VA_ARGS__"},
		{DefineMacro("__VA_ARGS__"), "__VA_ARGS__"},
		{DefineMacro("A=#"), ""},
		{UndefineMacro(""), "invalid macro name"},
		{UndefineMacro("A=1"), "invalid macro name"},
		{UndefineMacro("A B"), "invalid macro name"},
		{UndefineMacro("1"), "invalid macro name"},
	} {
		_, err := PreprocessSourceForTarget("int x;\n", SourceOptions{Macros: []MacroOption{tc.option}}, TargetFor("arm64"))
		if tc.want == "" {
			continue // a lone # is a valid object-like replacement list here
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: error %v, want %q", tc.option, err, tc.want)
		}
	}
	for _, name := range []string{"__STDC__", "__STDC_VERSION__", "__STDC_HOSTED__", "__STDC_UTF_16__", "__STDC_UTF_32__", "__FILE__", "__LINE__", "__DATE__", "__TIME__",
		"__has_include", "__has_embed", "__has_c_attribute", "defined", "__STDC_IEC_559__", "__STDC_NO_ATOMICS__", "__STDC_EMBED_FOUND__"} {
		for _, opt := range []MacroOption{DefineMacro(name), DefineMacro(name + "=2"), UndefineMacro(name)} {
			_, err := PreprocessSourceForTarget("int x;\n", SourceOptions{Macros: []MacroOption{opt}}, TargetFor("arm64"))
			if err == nil || !strings.Contains(err.Error(), "predefined macro "+name) {
				t.Errorf("%+v: error %v", opt, err)
			}
		}
	}
	// An error stops preprocessing even when an earlier option was valid, and
	// names the option.
	_, err := PreprocessSourceForTarget("int x;\n", SourceOptions{Macros: []MacroOption{DefineMacro("A"), UndefineMacro("__STDC__")}}, TargetFor("arm64"))
	if err == nil || !strings.Contains(err.Error(), "-U__STDC__") {
		t.Errorf("error %v", err)
	}
}
