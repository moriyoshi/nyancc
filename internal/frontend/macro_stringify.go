package frontend

import "strings"

// stringifyMacroArgument applies N3220 6.10.5.2 to the unexpanded argument.
// This implementation escapes backslashes starting universal character names.
func stringifyMacroArgument(argument []expansionToken) string {
	var result strings.Builder
	result.WriteByte('"')
	first := true
	pendingSpace := false
	for _, token := range argument {
		if token.Kind == PpNewline {
			pendingSpace = true
			continue
		}
		if !first && (pendingSpace || token.Space) {
			result.WriteByte(' ')
		}
		pendingSpace = false
		first = false
		if token.Kind != ppString && token.Kind != ppCharacter {
			spelling := token.SourceSpelling()
			for i := 0; i < len(spelling); i++ {
				// Only a backslash outside a literal that begins a universal
				// character name is doubled (implementation-defined); a stray
				// backslash token is spelled as is (6.10.5.2p3).
				if spelling[i] == '\\' && i+1 < len(spelling) && (spelling[i+1] == 'u' || spelling[i+1] == 'U') {
					result.WriteByte('\\')
				}
				result.WriteByte(spelling[i])
			}
			continue
		}
		for i := 0; i < len(token.Text); i++ {
			c := token.Text[i]
			if c == '"' || c == '\\' {
				result.WriteByte('\\')
			}
			result.WriteByte(c)
		}
	}
	result.WriteByte('"')
	return result.String()
}
