package frontend

import (
	"strings"
	"testing"
)

// Native fuzz targets. `go test -fuzz=FuzzRobustX` explores; a plain
// `go test` replays the seeds below and testdata/fuzz.

func robustAddSeeds(f *testing.F, n int) {
	for i, s := range robustSeeds {
		if n > 0 && i >= n {
			break
		}
		f.Add(s)
		// A source without its final newline is accepted; seed that form too.
		if stripped := strings.TrimSuffix(s, "\n"); stripped != s {
			f.Add(stripped)
		}
	}
}

func FuzzRobustLexer(f *testing.F) {
	robustAddSeeds(f, 0)
	f.Add("a \\")
	f.Add("a\n\\\n")
	f.Add("/* c")
	f.Add("// c \\")
	f.Add("a\\\r\n")
	f.Add("a\\\n b ??/\n \"\\\n\" '\\x' <::> %:%: R\"x(\" /* \x00 */ // \xff\n")
	f.Fuzz(func(t *testing.T, src string) {
		_, _ = LexSourceFile(src, 0)
	})
}

func FuzzRobustLiterals(f *testing.F) {
	for _, s := range []string{"\"abc\"", "L\"\\u00e9\\U0001F600\"", "u8\"\\xff\"", "'ab'", "'\\0'", "u'\\U00110000'", "\"\\400\"", "\"\\x\"",
		"\"a\" \"b\" L\"c\"", "U'x'", "'\\777'", "\"\\u0041\"", "\"\\ud800\"", "'", "\"\\", "u8'a'", "\"\\q\""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		tokens, err := LexSourceFile(s, 0)
		if err != nil {
			return
		}
		for _, tok := range tokens {
			switch tok.Kind {
			case ppCharacter:
				_, _, _ = parseCharacterConstant(tok, TargetFor("arm64"))
			case ppString:
				_, _, _ = decodeCStringLiterals([]PpToken{tok}, TargetFor("arm64"))
			}
		}
		_, _, _ = decodeCStringLiterals(tokens, TargetFor("arm64"))
	})
}
