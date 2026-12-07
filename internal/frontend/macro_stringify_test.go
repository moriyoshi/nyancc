package frontend

import "testing"

func TestStringifyMacroArgument(t *testing.T) {
	token := func(kind PpKind, spelling string, space bool) expansionToken {
		return expansionToken{PpToken: PpToken{Kind: kind, Text: spelling, Space: space}}
	}
	q, slash := string(byte(34)), string(byte(92))
	cases := []struct {
		name     string
		argument []expansionToken
		want     string
	}{
		{"empty", nil, q + q},
		{"adjacent", []expansionToken{
			token(ppIdentifier, "a", true), token(ppPunctuator, "+", false),
			token(ppIdentifier, "b", false),
		}, q + "a+b" + q},
		{"spaces and raw tokens", []expansionToken{
			{PpToken: PpToken{Kind: ppIdentifier, Text: "MACRO", Space: true}, hidden: hideSet(nil).add("MACRO")},
			token(ppPunctuator, "(", true), token(PpNumber, "12", false),
			token(ppPunctuator, ")", false),
		}, q + "MACRO (12)" + q},
		{"newline whitespace", []expansionToken{
			token(PpNewline, "", false), token(ppIdentifier, "a", false),
			token(PpNewline, "", false), token(ppIdentifier, "b", false),
			token(PpNewline, "", false),
		}, q + "a b" + q},
		{"quoted literals", []expansionToken{
			token(ppString, q+"a"+slash+q+"b"+slash+slash+"c"+q, false),
			token(ppCharacter, "'"+slash+"n'", true),
		}, q + slash + q + "a" + slash + slash + slash + q + "b" + slash + slash + slash + slash + "c" + slash + q + " '" + slash + slash + "n'" + q},
		{"character double quote", []expansionToken{
			token(ppCharacter, "'"+q+"'", false),
		}, q + "'" + slash + q + "'" + q},
		{"universal character name", []expansionToken{
			token(ppString, q+slash+"u1234"+q, false),
		}, q + slash + q + slash + slash + "u1234" + slash + q + q},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := stringifyMacroArgument(tc.argument); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
