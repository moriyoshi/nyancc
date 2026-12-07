package cparse

import "github.com/nyanjit/nyancc/internal/frontend"

// TokenKind classifies a preprocessing token.
type TokenKind uint8

const (
	IdentifierToken TokenKind = iota + 1
	NumberToken
	StringToken
	CharToken
	PunctuatorToken
	HeaderNameToken
	OtherToken
)

func (k TokenKind) String() string {
	return [...]string{"invalid", "identifier", "number", "string", "character", "punctuator", "header-name", "other"}[k]
}

// Expansion is one macro invocation a token came out of.
type Expansion struct {
	Macro string
	// Pos is the invocation (the macro name token); zero when unknown.
	Pos Position
}

// Token is a preprocessing token of the unit after macro expansion.
type Token struct {
	Kind TokenKind
	// Text is the token's spelling, with digraphs in their canonical form;
	// Spelling is the exact source spelling when it differs from Text.
	Text     string
	Spelling string
	// Pos is the presumed position (it follows #line).
	Pos Position
	// SpaceBefore says that white space preceded the token on its line.
	SpaceBefore bool
	// Expansion lists the macro invocations the token was produced by,
	// innermost first; empty for a token written in the source.
	Expansion []Expansion
}

func convertTokens(in []frontend.PpToken, name func(string) string) []Token {
	out := make([]Token, 0, len(in))
	for _, t := range in {
		var kind TokenKind
		switch t.Kind.Class() {
		case "identifier":
			kind = IdentifierToken
		case "number":
			kind = NumberToken
		case "string":
			kind = StringToken
		case "character":
			kind = CharToken
		case "punctuator":
			kind = PunctuatorToken
		case "header-name":
			kind = HeaderNameToken
		case "newline", "eof":
			continue
		default:
			kind = OtherToken
		}
		tok := Token{Kind: kind, Text: t.Text, SpaceBefore: t.Space,
			Pos: Position{File: name(t.Pos.Name), Line: t.Pos.Line, Col: t.Pos.Column()}}
		if sp := t.SourceSpelling(); sp != t.Text {
			tok.Spelling = sp
		}
		for _, f := range t.ExpansionChain() {
			tok.Expansion = append(tok.Expansion, Expansion{Macro: f.Macro, Pos: Position{File: name(f.File), Line: f.Line, Col: f.Column}})
		}
		out = append(out, tok)
	}
	return out
}

// MacroDef is a macro of the final macro table.
type MacroDef struct {
	Name     string
	Function bool // function-like
	Variadic bool
	Params   []string
	// Body is the replacement list with tokens separated by a space where the
	// source had white space.
	Body string
	// Pos is the #define (the macro name); zero for a predefined macro.
	Pos Position
	// Predefined is set for macros the compiler defines (platform macros, the
	// standard ones) and for those given in Config.Macros.
	Predefined bool
}

func macroDefsFrom(in []frontend.MacroInfo, name func(string) string) []MacroDef {
	out := make([]MacroDef, 0, len(in))
	for _, m := range in {
		d := MacroDef{Name: m.Name, Function: m.Function, Variadic: m.Variadic, Params: m.Params, Body: m.Body, Predefined: m.Predefined}
		if !m.Predefined {
			d.Pos = Position{File: name(m.Pos.Name), Line: m.Pos.Line, Col: m.Pos.Column()}
		}
		out = append(out, d)
	}
	return out
}

func macroDefs(files interface{ Macros() []frontend.MacroInfo }, name func(string) string) []MacroDef {
	return macroDefsFrom(files.Macros(), name)
}
