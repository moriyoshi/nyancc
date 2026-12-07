package frontend

import "strings"

func (p *preprocessor) warnDelimitedLiteralEscapes(tokens []PpToken) {
	for _, token := range tokens {
		p.warnDelimitedLiteralEscape(token)
	}
}

func (p *preprocessor) warnDelimitedLiteralEscape(token PpToken) {
	if escape := delimitedLiteralEscape(token); escape != 0 {
		p.warningf(token.Pos, "warning: brace-delimited escape \\%c{...} is a Nyancc extension", escape)
	}
}

// delimitedLiteralEscape finds a delimited escape in a literal token without
// interpreting its contents. Escaped backslashes cannot start an escape.
func delimitedLiteralEscape(token PpToken) byte {
	var quote byte
	switch token.Kind {
	case ppString:
		quote = '"'
	case ppCharacter:
		quote = '\''
	default:
		return 0
	}
	q := strings.IndexByte(token.Text, quote)
	if q < 0 || len(token.Text) < q+2 || token.Text[len(token.Text)-1] != quote {
		return 0
	}
	content := token.Text[q+1 : len(token.Text)-1]
	for i := 0; i < len(content); i++ {
		if content[i] != '\\' || i+1 >= len(content) {
			continue
		}
		i++
		if (content[i] == 'x' || content[i] == 'o' || content[i] == 'u') && i+1 < len(content) && content[i+1] == '{' {
			return content[i]
		}
	}
	return 0
}
