package nyancc

import (
	"runtime"
	"strings"

	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// Preprocess runs the preprocessor on source and returns the token stream as
// text (the -E option). The output has no line markers (it resembles gcc -E -P):
// a new line starts whenever a token comes from a different line or file than
// the previous one, and a space is written where the source had white space,
// inside a macro expansion, or where two tokens would otherwise fuse. Comments
// are gone, as in any preprocessor output. The target's architecture
// (default: the host) selects the predefined macros.
func Preprocess(source string, options SourceOptions, spec compile.TargetSpec) (string, error) {
	arch := spec.Architecture
	if arch == "" {
		arch = runtime.GOARCH
	}
	tokens, err := frontend.PreprocessSourceForTarget(source, options, unitTarget(arch, options))
	if err != nil {
		return "", err
	}
	var b strings.Builder
	var prev frontend.PpToken
	have := false
	for _, t := range tokens {
		if t.Kind == frontend.PpEOF || t.Kind == frontend.PpNewline {
			continue
		}
		text := t.SourceSpelling()
		if text == "" {
			continue
		}
		if have {
			switch {
			case t.Pos.Name != prev.Pos.Name || t.Pos.Line > prev.Pos.Line:
				b.WriteByte('\n')
			case t.Space || t.Exp != nil || prev.Exp != nil || wouldFuse(prev.SourceSpelling(), text):
				b.WriteByte(' ')
			}
		}
		b.WriteString(text)
		prev, have = t, true
	}
	if have {
		b.WriteByte('\n')
	}
	return b.String(), nil
}

func wouldFuse(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	word := func(c byte) bool {
		return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
	}
	x, y := a[len(a)-1], b[0]
	if word(x) && word(y) {
		return true
	}
	return !word(x) && !word(y) && strings.ContainsRune("+-*/<>=&|!%^.#:", rune(x)) && strings.ContainsRune("+-*/<>=&|!%^.#:", rune(y))
}
