package frontend

import (
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

func TestBraceDelimitedEscapeWarningsAndValues(t *testing.T) {
	for _, tc := range []struct {
		name, literal, escape string
		character             bool
	}{
		{"string hex", `"\x{41}"`, `\x`, false},
		{"string octal", `"\o{101}"`, `\o`, false},
		{"string unicode", `"\u{41}"`, `\u`, false},
		{"character hex", `'\x{41}'`, `\x`, true},
		{"character octal", `'\o{101}'`, `\o`, true},
		{"character unicode", `'\u{41}'`, `\u`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var warnings []string
			tokens, err := PreprocessSourceWithOptions("#line 70 \"virtual.c\"\n"+tc.literal+"\n", SourceOptions{Name: "physical.c", Warning: func(s string) { warnings = append(warnings, s) }})
			if err != nil {
				t.Fatal(err)
			}
			if len(warnings) != 1 || !strings.Contains(warnings[0], "brace-delimited") || !strings.Contains(warnings[0], tc.escape) || !strings.Contains(warnings[0], "virtual.c:70:") {
				t.Fatalf("warnings = %q, want one diagnostic for %s at virtual.c:70", warnings, tc.escape)
			}
			var literal PpToken
			for _, tok := range tokens {
				if tok.Kind == ppString || tok.Kind == ppCharacter {
					literal = tok
					break
				}
			}
			if literal.Text != tc.literal {
				t.Fatalf("literal = %q, want %q", literal.Text, tc.literal)
			}
			if tc.character {
				value, _, err := parseCharacterConstant(literal, TargetFor("amd64"))
				if err != nil || value != 'A' {
					t.Fatalf("character value = %d, error %v", value, err)
				}
			} else {
				_, units, err := decodeCStringLiterals([]PpToken{literal}, TargetFor("amd64"))
				if err != nil || !reflect.DeepEqual(units, []uint64{'A', 0}) {
					t.Fatalf("string units = %v, error %v", units, err)
				}
			}
		})
	}
}

func TestBraceDelimitedEscapeWarningsInExpansionAndConditions(t *testing.T) {
	source := `#define CHAR '\x{41}'
#define STRING "\o{101}"
#line 100 "expanded.c"
STRING
#if CHAR == 65 && '\u{41}' == 65
selected
#else
wrong
#endif
`
	var warnings []string
	tokens, err := PreprocessSourceWithOptions(source, SourceOptions{Warning: func(s string) { warnings = append(warnings, s) }})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, tok := range tokens {
		if tok.Kind != PpNewline && tok.Kind != PpEOF {
			got = append(got, tok.Text)
		}
	}
	if !reflect.DeepEqual(got, []string{`"\o{101}"`, "selected"}) {
		t.Fatalf("tokens = %q", got)
	}
	if len(warnings) != 3 {
		t.Fatalf("warnings = %q, want three", warnings)
	}
	for _, want := range []struct{ escape, location string }{{`\o`, "expanded.c:100:"}, {`\x`, "expanded.c:101:"}, {`\u`, "expanded.c:101:"}} {
		found := false
		for _, warning := range warnings {
			if strings.Contains(warning, "brace-delimited") && strings.Contains(warning, want.escape) && strings.Contains(warning, want.location) {
				found = true
			}
		}
		if !found {
			t.Errorf("warnings %q missing %s at %s", warnings, want.escape, want.location)
		}
	}
}

func TestBraceDelimitedEscapeWarningsSkipNonLiterals(t *testing.T) {
	source := `#define STR(x) #x
#define UNUSED "\x{41}"
"\\x{41}"
STR("\u{41}")
#if 0
"\x{41}" '\o{101}'
#if '\u{41}' == 65
bad
#endif
#elif 1
ok
#elif '\x{41}' == 65
bad
#endif
`
	var warnings []string
	_, err := PreprocessSourceWithOptions(source, SourceOptions{Warning: func(s string) { warnings = append(warnings, s) }})
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %q", warnings)
	}
}

func TestBraceDelimitedEscapesConsumedByDirectives(t *testing.T) {
	const source = `#line 10 "logical\x{2e}c"
_Pragma("custom '\o{101}'")
#embed "data" limit('\u{0001}')
`
	var warnings []string
	tokens, err := PreprocessSourceWithOptions(source, SourceOptions{
		Name:      "physical.c",
		IncludeFS: fstest.MapFS{"data": {Data: []byte{17, 18}}},
		Warning:   func(message string) { warnings = append(warnings, message) },
	})
	if err != nil {
		t.Fatal(err)
	}
	var output []string
	for _, token := range tokens {
		if token.Kind != PpNewline && token.Kind != PpEOF {
			output = append(output, token.Text)
		}
	}
	if !reflect.DeepEqual(output, []string{"17"}) {
		t.Errorf("tokens = %q, want embedded byte 17", output)
	}
	if len(warnings) != 3 {
		t.Fatalf("warnings = %q, want a diagnostic for each directive", warnings)
	}
	for i, location := range []string{"physical.c:1:", "logical.c:10:", "logical.c:11:"} {
		if !strings.HasPrefix(warnings[i], location) || !strings.Contains(warnings[i], "brace-delimited escape") {
			t.Errorf("warning %q, want a brace-delimited escape at %s", warnings[i], location)
		}
	}
}
