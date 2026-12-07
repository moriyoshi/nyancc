package frontend

import "testing"

func TestVariadicMacroDiagnostics(t *testing.T) {
	for _, source := range []string{
		"#define F(a, b, ...) a\nF(1)\n",
		"#define F(..., a) a\n",
		"#define F(...) __VA_OPT__ x\n",
		"#define F(...) __VA_OPT__((x)\n",
		"#define F(...) __VA_OPT__(__VA_OPT__(x))\n",
		"#define F(...) __VA_OPT__(## x)\n",
		"#define F(x) __VA_ARGS__\n",
		"#define F(...) x\n#define F() x\n",
		"#define F(...) , ## __VA_ARGS__\nF(x)\n",
	} {
		if _, err := PreprocessSource(source); err == nil {
			t.Errorf("accepted %q", source)
		}
	}
}

// N3220 6.10.5p5 restricts these identifiers to variadic replacement lists.
func TestVariadicIdentifiersCannotBeMacroNames(t *testing.T) {
	for _, name := range []string{"__VA_ARGS__", "__VA_OPT__"} {
		for _, directive := range []string{"define", "undef"} {
			source := "#" + directive + " " + name + "\n"
			if _, err := PreprocessSource(source); err == nil {
				t.Errorf("%q: expected a constraint diagnostic", source)
			}
		}
	}
	checkPreprocessing(t, "#define F(...) __VA_OPT__(__VA_ARGS__)\nF(one) F()\n", []string{"one"})
}

func TestVariadicIdentifiersOutsideReplacementLists(t *testing.T) {
	for _, name := range []string{"__VA_ARGS__", "__VA_OPT__"} {
		for _, source := range []string{
			name + "\n",
			"#if " + name + "\n#endif\n",
			"#ifdef " + name + "\n#endif\n",
			"#if 0\n#elif " + name + "\n#endif\n",
			"#if 0\n#elifdef " + name + "\n#endif\n",
			"#pragma test " + name + "\n",
			"#define F(" + name + ", ...) 1\n",
		} {
			if _, err := PreprocessSource(source); err == nil {
				t.Errorf("%q: expected a constraint diagnostic", source)
			}
		}
		checkPreprocessing(t, "#if 0\n"+name+"\n#define F "+name+"\n#endif\n#if 1\nok\n#elif "+name+"\n#endif\n", []string{"ok"})
	}
	checkPreprocessing(t, "#define F(...) __VA_OPT__(__VA_ARGS__)\n#define G(...) F(__VA_ARGS__)\nG(hello)\n", []string{"hello"})
	checkPreprocessing(t, "#if __has_include(<__VA_ARGS__>) || __has_embed(<__VA_OPT__>)\nfound\n#endif\nok\n", []string{"ok"})
}
