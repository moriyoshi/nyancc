package frontend

import (
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

func embedTokens(t *testing.T, source string) []PpToken {
	t.Helper()
	tokens, err := LexSource(source + "\n")
	if err != nil {
		t.Fatal(err)
	}
	return tokens[:len(tokens)-2]
}

func embedTexts(tokens []PpToken) []string {
	var result []string
	for _, tok := range tokens {
		result = append(result, tok.Text)
	}
	return result
}

func TestEmbedResource(t *testing.T) {
	p := preprocessor{macros: macroTable{}, options: SourceOptions{Name: "src/main.c", IncludePaths: []string{"inc"}, IncludeFS: fstest.MapFS{
		"src/data.bin": {Data: []byte{0, 255, 3}}, "inc/data.bin": {Data: []byte{4}}, "empty": {Data: []byte{}},
	}}}
	for _, tc := range []struct {
		input string
		want  []string
	}{
		{`"data.bin"`, []string{"0", ",", "255", ",", "3"}},
		{`<data.bin> limit(1 + 1) prefix(9,) suffix(,8)`, []string{"9", ",", "4", ",", "8"}},
		{`"data.bin" __limit__(2)`, []string{"0", ",", "255"}},
		{`"data.bin" limit(0) prefix(4) suffix(5) if_empty(7)`, []string{"7"}},
		{`<empty> if_empty(8,9)`, []string{"8", ",", "9"}},
	} {
		t.Run(tc.input, func(t *testing.T) {
			got, err := p.embed(PpToken{}, embedTokens(t, tc.input), "src/main.c")
			if err != nil || !reflect.DeepEqual(embedTexts(got), tc.want) {
				t.Fatalf("got %v, error %v; want %v", embedTexts(got), err, tc.want)
			}
		})
	}
}

func TestEmbedErrors(t *testing.T) {
	p := preprocessor{macros: macroTable{}, options: SourceOptions{IncludeFS: fstest.MapFS{"data": {Data: []byte{1}}}}}
	for _, input := range []string{`"missing"`, `"../data"`, `"data" limit(-1)`, `"data" limit(defined(X))`, `"data" limit(1) __limit__(2)`, `"data" prefix`, `"data" prefix((1)`, `"data" ext::thing(1)`, `"data" nonsense(1)`} {
		if _, err := p.embed(PpToken{}, embedTokens(t, input), ""); err == nil {
			t.Errorf("accepted %s", input)
		}
	}
}

func TestResourceQueries(t *testing.T) {
	p := preprocessor{macros: macroTable{}, options: SourceOptions{IncludeFS: fstest.MapFS{"data": {Data: []byte{3}}, "empty": {Data: []byte{}}}}}
	for _, tc := range []struct{ input, want string }{
		{`__has_include("data")`, "1"}, {`__has_include("missing")`, "0"},
		{`__has_embed("data")`, "1"}, {`__has_embed("empty")`, "2"},
		{`__has_embed("data" limit(0))`, "2"}, {`__has_embed("missing")`, "0"},
		{`__has_embed("data" vendor::option(1))`, "0"},
	} {
		got, err := p.replaceResourceQueries(embedTokens(t, tc.input), "")
		if err != nil || strings.Join(embedTexts(got), "") != tc.want {
			t.Errorf("%s: got %v, %v; want %s", tc.input, embedTexts(got), err, tc.want)
		}
	}
}

func TestEmbedLimitRejectsDefinedInResourceQueries(t *testing.T) {
	options := SourceOptions{IncludeFS: fstest.MapFS{"data": {Data: []byte{7}}}}
	const macros = "#define FLAG 1\n#define QUERY __has_embed\n#define HAS_FLAG defined(FLAG)\n"
	for _, condition := range []string{
		`__has_embed("data" limit(defined(FLAG)))`,
		`__has_embed("data" limit(defined FLAG))`,
		`QUERY("data" limit(defined(FLAG)))`,
		`QUERY("data" limit(HAS_FLAG))`,
	} {
		_, err := PreprocessSourceWithOptions(macros+"#if "+condition+"\n#endif\n", options)
		if err == nil || !strings.Contains(err.Error(), "defined is not allowed in embed limit") {
			t.Errorf("%s: got %v, want embed limit diagnostic", condition, err)
		}
	}
}

func TestEmbedQueryKeepsDefinedInDecoration(t *testing.T) {
	options := SourceOptions{IncludeFS: fstest.MapFS{
		"data":          {Data: []byte{7}},
		"defined(FLAG)": {Data: []byte{8}},
	}}
	const source = `
#define FLAG 1
#define QUERY __has_embed
#define NAME "data"
#if defined(FLAG) && __has_embed("data" prefix(defined)) == __STDC_EMBED_FOUND__
direct
#endif
#if QUERY(NAME suffix({defined, defined(FLAG)})) == __STDC_EMBED_FOUND__ && defined NAME
alias
#endif
#if QUERY(<defined(FLAG)>) == __STDC_EMBED_FOUND__
angle
#endif
`
	tokens, err := PreprocessSourceWithOptions(source, options)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, token := range tokens {
		if token.Kind != PpNewline && token.Kind != PpEOF {
			got = append(got, token.Text)
		}
	}
	if want := []string{"direct", "alias", "angle"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestEmbedLimitMacroExpansionOnce(t *testing.T) {
	options := SourceOptions{IncludeFS: fstest.MapFS{"data": {Data: []byte{7}}}}
	source := `#define X X+1
#define RESOURCE "data"
#if __has_embed("data" limit(2-X)) == __STDC_EMBED_FOUND__
query_found
#endif
#embed RESOURCE limit(2-X)
#embed "data" limit(2-X)
`
	tokens, err := PreprocessSourceWithOptions(source, options)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, token := range tokens {
		if token.Kind != PpNewline && token.Kind != PpEOF {
			got = append(got, token.Text)
		}
	}
	want := []string{"query_found", "7", "7"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestEmbedDecorationMacroExpansionOnce(t *testing.T) {
	options := SourceOptions{IncludeFS: fstest.MapFS{
		"data": {Data: []byte{7}}, "empty": {},
	}}
	const source = `
#define X X+1
#define DATA "data"
#define EMPTY "empty"
#embed "data" prefix(X,) suffix(,X)
#embed DATA prefix(X,) suffix(,X)
#embed "empty" if_empty(X)
#embed EMPTY if_empty(X)
`
	tokens, err := PreprocessSourceWithOptions(source, options)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	var line []string
	for _, token := range tokens {
		if token.Kind == PpNewline {
			if len(line) != 0 {
				lines = append(lines, strings.Join(line, " "))
				line = nil
			}
		} else if token.Kind != PpEOF {
			line = append(line, token.Text)
		}
	}
	want := []string{"X + 1 , 7 , X + 1", "X + 1 , 7 , X + 1", "X + 1", "X + 1"}
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("got %q, want %q", lines, want)
	}
}

func TestEmbedLimitConditionalQueries(t *testing.T) {
	options := SourceOptions{Name: "src/main.c", IncludeFS: fstest.MapFS{"src/data": {Data: []byte{7, 8}}, "src/present": {Data: []byte{1}}}}
	source := `#embed "data" limit(__has_include("present"))
#if __has_embed("data" limit(__has_include("missing"))) == __STDC_EMBED_EMPTY__
empty
#endif
#embed "data" limit(__has_embed("data") == __STDC_EMBED_FOUND__)
#embed "data" limit(__has_c_attribute(deprecated) > 0)
`
	tokens, err := PreprocessSourceWithOptions(source, options)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, token := range tokens {
		if token.Kind != PpNewline && token.Kind != PpEOF {
			got = append(got, token.Text)
		}
	}
	if want := []string{"7", "empty", "7", "7"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}
