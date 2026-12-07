package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"testing"
)

func TestConditionalGroups(t *testing.T) {
	source := "#define FLAG 1\n#define VALUE 3\n" +
		"#if defined FLAG && defined(FLAG) && VALUE == 3\nyes\n" +
		"#if 0\n#error skipped\n#else\nnested\n#endif\n" +
		"#elif 1 / 0\nbad\n#else\nbad\n#endif\n" +
		"#if 0\n#define HIDDEN 1\n#unknown ignored\n" +
		"#if invalid +\n#error ignored\n#endif\n" +
		"#elifdef FLAG\nselected\n#elifndef HIDDEN\nbad\n#endif\n" +
		"#ifndef HIDDEN\nvisible\n#endif\n" +
		"#ifdef HIDDEN\nbad\n#elifndef HIDDEN\nlast\n#endif\n"
	checkPreprocessing(t, source, []string{"yes", "nested", "selected", "visible", "last"})
}

func TestConditionalActiveMultilineMacros(t *testing.T) {
	source := "#define F(x) x\n#if 1\nF\n(42)\n#endif\n"
	checkPreprocessing(t, source, []string{"42"})
}

func TestConditionalBitPreciseConstants(t *testing.T) {
	source := "#include <limits.h>\n" +
		"#if BITINT_MAXWIDTH != 64\n#error bad bit width\n#endif\n" +
		"#if -1uwb > 1 && (3wb + 1wb) == 4 && ~0uwb > 1\nyes\n#endif\n"
	tokens, err := frontend.PreprocessSourceWithOptions(source, SourceOptions{IncludeFS: StandardHeaders()})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tok := range tokens {
		if tok.Text == "yes" {
			found = true
		}
	}
	if !found {
		t.Fatal("bit-precise preprocessing condition was false")
	}
}
