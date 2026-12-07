package frontend

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

type SourcePosition struct {
	Line, column int
	Name         string
}

func (p SourcePosition) Errorf(format string, args ...any) error {
	if p.Name != "" {
		return fmt.Errorf("%s:%d:%d: %s", p.Name, p.Line, p.column, fmt.Sprintf(format, args...))
	}
	return fmt.Errorf("%d:%d: %s", p.Line, p.column, fmt.Sprintf(format, args...))
}

type PpKind uint8

const (
	PpEOF PpKind = iota
	PpNewline
	ppIdentifier
	PpNumber
	ppString
	ppCharacter
	ppHeader
	ppPunctuator
	ppOther
	ppPragma // Internal marker preserving a standard pragma through parsing.
	ppDefined
	ppDefinedOperand
)

type PpToken struct {
	Kind     PpKind
	Text     string
	Pos      SourcePosition
	spelling string // Original spelling when it differs from the identifier value.
	Space    bool   // Whitespace or a replaced comment precedes the token on its line.
	pack     uint8  // On struct and union: the #pragma pack limit in effect (0 for none).
	flags    uint8  // loc* bits; see locSynthesized.
	// loc is the exact physical spelling location. Unlike pos, which is the
	// presumed location and follows #line, it never changes.
	loc srcLoc
	// exp is the macro invocation this token came out of, shared by all tokens
	// of that expansion (nil for tokens written in the source).
	Exp *Expansion
}

func (t PpToken) SourceSpelling() string {
	if t.spelling != "" {
		return t.spelling
	}
	return t.Text
}

func decimalDigit(c byte) bool { return c >= '0' && c <= '9' }
func identifierStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}
func identifierContinue(c byte) bool { return identifierStart(c) || decimalDigit(c) }

func ppNumberEnd(s string, i int) int {
	for i++; i < len(s); i++ {
		c := s[i]
		if (c == 'e' || c == 'E' || c == 'p' || c == 'P') && i+1 < len(s) &&
			(s[i+1] == '+' || s[i+1] == '-') {
			i++
			continue
		}
		if c == '\'' && i+1 < len(s) && identifierContinue(s[i+1]) {
			i++
			continue
		}
		if c >= utf8.RuneSelf || c == '\\' {
			r, width, err := identifierRune(s[i:])
			if err == nil && identifierAllowed(r, false) {
				i += width - 1
				continue
			}
		}
		if !identifierContinue(c) && c != '.' {
			break
		}
	}
	return i
}

func quotedEnd(s string, start int) int {
	quote := s[start]
	for i := start + 1; i < len(s) && s[i] != '\n'; i++ {
		if s[i] == quote {
			return i + 1
		}
		if s[i] == '\\' {
			if i+1 == len(s) || s[i+1] == '\n' {
				break
			}
			i++
		}
	}
	return 0
}

// Test longer punctuators first (N3220 6.4). Digraphs retain their spelling.
var ppPunctuators = []string{
	"%:%:", "<<=", ">>=", "...",
	"->", "++", "--", "<<", ">>", "<=", ">=", "==", "!=", "&&", "||",
	"*=", "/=", "%=", "+=", "-=", "&=", "^=", "|=", "##", "::",
	"<:", ":>", "<%", "%>", "%:",
	"[", "]", "(", ")", "{", "}", ".", "&", "*", "+", "-", "~", "!", "/",
	"%", "<", ">", "^", "|", "?", ":", ";", "=", ",", "#",
}

// LexSource tokenizes source and rejects an unmatched quote character, which
// cannot be part of any token.
func LexSource(source string) ([]PpToken, error) {
	tokens, err := lexSourceTokens(source)
	if err != nil {
		return nil, err
	}
	for _, token := range tokens {
		if token.Kind == ppOther && (token.Text == "'" || token.Text == `"`) {
			return nil, token.Pos.Errorf("unterminated literal")
		}
	}
	return tokens, nil
}

// lexSourceTokens is lexSource except that an unmatched quote becomes a lone
// token. Skipped conditional groups are still tokenized (6.10.1), and 6.4
// leaves such a character undefined only if it survives into translation
// phase 7, so the preprocessor defers the diagnostic to active code.
func lexSourceTokens(source string) ([]PpToken, error) {
	return LexSourceFile(source, 0)
}

// LexSourceFile lexes source whose physical file has the given id in the
// preprocessor's sourceMap (0 when there is none). Token text points into the
// source itself unless a line splice or CRLF forced a logical copy.
func LexSourceFile(source string, file uint32) ([]PpToken, error) {
	return lexSourceFileWarn(source, file, nil, nil)
}

// lexSourceFileWarn is lexSourceFile that also reports a backslash at the end
// of the file (a splice with nothing after it) through warn, when it is set.
func lexSourceFileWarn(source string, file uint32, warn func(SourcePosition), check *checkpoint) ([]PpToken, error) {
	if uint64(len(source)) >= 1<<32-4 {
		return nil, fmt.Errorf("source is too large")
	}
	lt, err := newLogicalText(source)
	if err != nil {
		return nil, err
	}
	if lt.eofSplice != nil && warn != nil {
		warn(*lt.eofSplice)
	}
	s := lt.text
	tokens := make([]PpToken, 0, 256)
	tr := newPosTracker(lt)
	space := false
	formSpace := false
	lineTokens := 0
	headerNext := false
	directive := false
	resourceQueries := false
	for i := 0; i < len(s); {
		if check != nil {
			check.tick()
		}
		start := i
		c := s[i]
		headerEnd := 0
		if c == '<' || c == '"' {
			inQuery := false
			if resourceQueries && lineTokens >= 2 && tokens[len(tokens)-1].Text == "(" {
				operator := tokens[len(tokens)-2]
				inQuery = operator.Kind == ppIdentifier && (operator.Text == "__has_include" || operator.Text == "__has_embed")
			}
			if headerNext || inQuery {
				close := byte('>')
				if c == '"' {
					close = '"'
				}
				end := i + 1
				for end < len(s) && s[end] != close && s[end] != '\n' {
					end++
				}
				if end < len(s) && s[end] == close && end != i+1 {
					headerEnd = end + 1
				} else if headerNext {
					return nil, tr.at(start).Errorf("invalid header name")
				}
			}
		}
		var kind PpKind
		switch {
		case c == '\n':
			tokens = appendToken(tokens, PpToken{Kind: PpNewline, Text: "\n", Pos: tr.at(i), loc: lt.loc(file, i, i+1)})
			i++
			space, formSpace, lineTokens, headerNext, directive = false, false, 0, false, false
			resourceQueries = false
			continue
		case strings.ContainsRune(" \t\v\f", rune(c)):
			space = true
			if (c == '\v' || c == '\f') && directive {
				formSpace = true
			}
			i++
			continue
		case strings.HasPrefix(s[i:], "//"):
			for i < len(s) && s[i] != '\n' {
				i++
			}
			space = true
			continue
		case strings.HasPrefix(s[i:], "/*"):
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return nil, tr.at(i).Errorf("unterminated block comment")
			}
			i += end + 4
			space = true
			continue
		case headerEnd != 0:
			i, kind = headerEnd, ppHeader
		case decimalDigit(c) || c == '.' && i+1 < len(s) && decimalDigit(s[i+1]):
			i, kind = ppNumberEnd(s, i), PpNumber
		default:
			quoteStart := i
			var decoded strings.Builder
			for i < len(s) {
				r, width, runeErr := identifierRune(s[i:])
				if runeErr != nil {
					return nil, tr.at(i).Errorf("%v", runeErr)
				}
				if !identifierAllowed(r, i == start) {
					break
				}
				decoded.WriteRune(r)
				i += width
			}
			if i > start {
				kind = ppIdentifier
				if !identifierNFC(decoded.String()) {
					return nil, tr.at(start).Errorf("identifier is not in NFC")
				}
				switch s[start:i] {
				case "u8", "u", "U", "L":
					quoteStart = i
				}
			}
			if quoteStart < len(s) && (s[quoteStart] == '"' || s[quoteStart] == '\'') {
				i = quotedEnd(s, quoteStart)
				if i == 0 {
					// An unmatched quote is a lone preprocessing token (6.4p3,
					// undefined behavior if it survives to translation phase 7).
					// It must not be an error here because skipped groups are
					// still tokenized; active code rejects it later.
					if quoteStart != start {
						i = quoteStart // the prefix is an ordinary identifier
						kind = ppIdentifier
					} else {
						i, kind = start+1, ppOther
					}
				} else {
					kind = ppString
					if s[quoteStart] == '\'' {
						kind = ppCharacter
					}
				}
			} else if kind != ppIdentifier {
				i, kind = start+1, ppOther
				// A universal character name that is not part of another
				// preprocessing token is itself one preprocessing token.  The
				// same applies to an individual non-ASCII source character.
				if c == '\\' && start+1 < len(s) && (s[start+1] == 'u' || s[start+1] == 'U') {
					_, width, _ := identifierRune(s[start:])
					i = start + width
				} else if c >= utf8.RuneSelf {
					_, width := utf8.DecodeRuneInString(s[start:])
					i = start + width
				}
				for _, punct := range ppPunctuators {
					if strings.HasPrefix(s[start:], punct) {
						i, kind = start+len(punct), ppPunctuator
						break
					}
				}
			}
		}
		token := PpToken{Kind: kind, Text: s[start:i], Pos: tr.at(start), loc: lt.loc(file, start, i), Space: space}
		if formSpace {
			token.flags |= locFormSpace
		}
		if kind == ppIdentifier && strings.Contains(token.Text, `\`) {
			token.spelling = token.Text
			var value strings.Builder
			for rest := token.Text; rest != ""; {
				r, width, _ := identifierRune(rest)
				value.WriteRune(r)
				rest = rest[width:]
			}
			token.Text = value.String()
		}
		tokens = appendToken(tokens, token)
		if lineTokens == 0 {
			directive = token.Text == "#" || token.Text == "%:"
		}
		if directive && lineTokens == 1 {
			resourceQueries = token.Text == "if" || token.Text == "elif" || token.Text == "embed"
		}
		headerNext = directive && lineTokens == 1 && (token.Text == "include" || token.Text == "embed")
		lineTokens++
		space, formSpace = false, false
	}
	return appendToken(tokens, PpToken{Kind: PpEOF, Pos: tr.at(len(s)), loc: lt.loc(file, len(s), len(s))}), nil
}

// appendToken appends with a doubling growth policy. append grows large slices
// by 1.25x, so a million tokens would be copied about five times over; doubling
// copies them about twice and never reserves more than twice what is used.
func appendToken(tokens []PpToken, token PpToken) []PpToken {
	if len(tokens) == cap(tokens) {
		grown := make([]PpToken, len(tokens), 2*cap(tokens)+256)
		copy(grown, tokens)
		tokens = grown
	}
	return append(tokens, token)
}

// Class names the kind of a token for tools: "identifier", "number",
// "string", "character", "header-name", "punctuator", "other", "newline" or
// "eof".
func (k PpKind) Class() string {
	switch k {
	case PpEOF:
		return "eof"
	case PpNewline:
		return "newline"
	case ppIdentifier, ppDefined, ppDefinedOperand:
		return "identifier"
	case PpNumber:
		return "number"
	case ppString:
		return "string"
	case ppCharacter:
		return "character"
	case ppHeader:
		return "header-name"
	case ppPunctuator:
		return "punctuator"
	}
	return "other"
}
