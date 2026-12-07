package frontend

// Scalability regressions from audit round 4: inputs that were quadratic in
// macro nesting depth or block depth, and generated functions that exceeded
// nyanjit's per-function frame budget although few values were live at once.

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func r4Within(t *testing.T, limit time.Duration, what string, run func()) {
	t.Helper()
	start := time.Now()
	run()
	if elapsed := time.Since(start); elapsed > limit*slowFactor() {
		t.Errorf("%s took %v, want under %v", what, elapsed, limit)
	}
}

func r4Spell(tokens []PpToken) string {
	var parts []string
	for _, token := range tokens {
		if token.Kind != PpNewline {
			parts = append(parts, token.SourceSpelling())
		}
	}
	return strings.TrimSpace(strings.Join(parts, " "))
}

func TestAuditR4DeepMacroNesting(t *testing.T) {
	const depth = 16000
	var chain strings.Builder
	chain.WriteString("#define C0 1\n")
	for i := 1; i < depth; i++ {
		fmt.Fprintf(&chain, "#define C%d (C%d + 1)\n", i, i-1)
	}
	fmt.Fprintf(&chain, "C%d\n", depth-1)
	r4Within(t, 10*time.Second, "macro chain", func() {
		tokens, err := PreprocessSource(chain.String())
		if err != nil {
			t.Fatal(err)
		}
		if got := len(tokens); got < 2*depth {
			t.Fatalf("macro chain expanded to %d tokens", got)
		}
	})
	nested := "#define ID(x) x\n" + strings.Repeat("ID(", depth) + "3" + strings.Repeat(")", depth) + "\n"
	r4Within(t, 10*time.Second, "nested function-like macros", func() {
		tokens, err := PreprocessSource(nested)
		if err != nil {
			t.Fatal(err)
		}
		if got := r4Spell(tokens); got != "3" {
			t.Fatalf("nested ID = %q", got)
		}
	})
}

// Arguments that are read in place must still honour newlines, commas inside
// parentheses and the hide set of the invocation.
func TestAuditR4MacroArgumentShapes(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"newline in nested argument", "#define ID(x) x\n#define STR(x) #x\n#define XSTR(x) STR(x)\nXSTR(ID(ID(a\n b)))\n", `"a b"`},
		{"inner parentheses", "#define ID(x) x\n#define PAIR(a, b) a + b\nPAIR(ID((1, 2)), ID(ID(3)))\n", "( 1 , 2 ) + 3"},
		{"argument spans lines", "#define F(a, b) [a|b]\nF(1,\n 2)\n", "[ 1 | 2 ]"},
		{"nested self reference", "#define f(x) x f\nf(f(1))(2)\n", "1 f f ( 2 )"},
		{"object macro inside argument", "#define ID(x) x\n#define K ID(5)\nID(ID(K))\n", "5"},
		{"variadic with parentheses", "#define V(...) <__VA_ARGS__>\nV(ID(a, b), (c, d))\n", "< ID ( a , b ) , ( c , d ) >"},
		{"empty arguments", "#define ID(x) x\n#define Z() 7\nID(ID()) Z() ID(Z())\n", "7 7"},
		{"unterminated", "#define ID(x) x\nID(ID(1)\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tokens, err := PreprocessSource(tc.src)
			if tc.want == "" {
				if err == nil {
					t.Fatalf("expected an error, got %q", r4Spell(tokens))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := r4Spell(tokens); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAuditR4HideSet(t *testing.T) {
	var set hideSet
	names := make([]string, 5000)
	for i := range names {
		names[i] = fmt.Sprintf("N%d", i)
	}
	for i, name := range names {
		next := set.add(name)
		if set.has(name) || !next.has(name) {
			t.Fatalf("add(%q) changed the receiver or lost the name", name)
		}
		if next.add(name) != next {
			t.Fatalf("adding %q twice allocated", name)
		}
		set = next
		if set.count() != i+1 {
			t.Fatalf("count = %d, want %d", set.count(), i+1)
		}
	}
	even := hideSet(nil)
	for i := 0; i < len(names); i += 2 {
		even = even.add(names[i])
	}
	if got := set.intersect(even).count(); got != len(names)/2 {
		t.Fatalf("intersection size %d", got)
	}
	if got := even.union(set).count(); got != len(names) {
		t.Fatalf("union size %d", got)
	}
	if set.has("absent") || hideSet(nil).has("N0") {
		t.Fatal("false positive")
	}
}
