package frontend

import (
	"strconv"
	"strings"
)

// Standard pragmas are not macro-expanded. Unknown implementation-defined
// pragmas are ignored. Evaluation uses separate operations even when
// FP_CONTRACT ON permits contraction, and CX_LIMITED_RANGE ON permits the
// usual complex formulas; neither requires those optimizations.
func handlePragma(at PpToken, args []PpToken) error {
	if len(args) == 0 || args[0].Text != "STDC" {
		return nil
	}
	if len(args) != 3 {
		return at.Pos.Errorf("invalid STDC pragma")
	}
	name, value := args[1].Text, args[2].Text
	valid := false
	switch name {
	case "FP_CONTRACT", "FENV_ACCESS", "CX_LIMITED_RANGE":
		valid = value == "ON" || value == "OFF" || value == "DEFAULT"
	case "FENV_ROUND":
		valid = value == "FE_DOWNWARD" || value == "FE_TONEAREST" || value == "FE_TONEARESTFROMZERO" || value == "FE_TOWARDZERO" || value == "FE_UPWARD" || value == "FE_DYNAMIC"
	case "FENV_DEC_ROUND":
		// A well-formed standard pragma. nyancc has no decimal floating types
		// (__STDC_IEC_60559_DFP__ is not defined), so it has nothing to select.
		valid = value == "FE_DEC_DOWNWARD" || value == "FE_DEC_TONEAREST" || value == "FE_DEC_TONEARESTFROMZERO" || value == "FE_DEC_TOWARDZERO" || value == "FE_DEC_UPWARD" || value == "FE_DEC_DYNAMIC"
		if valid {
			return nil
		}
	}
	if !valid {
		return at.Pos.Errorf("invalid STDC pragma %s %s", name, value)
	}
	if name == "FENV_ACCESS" || name == "FENV_ROUND" && value != "FE_TONEARESTFROMZERO" || name == "FP_CONTRACT" || name == "CX_LIMITED_RANGE" {
		return nil
	}
	return at.Pos.Errorf("unsupported STDC pragma %s %s", name, value)
}

// packMarker is the text of the internal token that carries a #pragma pack
// through macro expansion to applyPackPragmas, in the order it occurs.
const packMarker = "\x00pack"

// pending is a reverse-order token stack, with the next token at its end.
func (p *preprocessor) consumePragma(at expansionToken, pending []expansionToken) ([]expansionToken, *PpToken, error) {
	var args []expansionToken
	for len(pending) > 0 && len(args) < 3 {
		t := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if t.Kind != PpNewline {
			args = append(args, t)
		}
	}
	if len(args) != 3 || args[0].Text != "(" || args[1].Kind != ppString || args[2].Text != ")" {
		return nil, nil, at.Pos.Errorf("_Pragma requires a parenthesized string literal")
	}
	p.warnDelimitedLiteralEscape(args[1].PpToken)
	s := args[1].Text
	q := strings.IndexByte(s, '"')
	if q < 0 || len(s) < q+2 || s[len(s)-1] != '"' {
		return nil, nil, at.Pos.Errorf("invalid _Pragma string literal")
	}
	s = s[q+1 : len(s)-1]
	var destringized strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && (s[i+1] == '\\' || s[i+1] == '"') {
			i++
		}
		destringized.WriteByte(s[i])
	}
	tokens, err := LexSource(destringized.String() + "\n")
	if err != nil {
		return nil, nil, at.Pos.Errorf("invalid _Pragma contents: %v", err)
	}
	var pragma []PpToken
	for _, t := range tokens {
		if t.Kind == PpEOF || t.Kind == PpNewline {
			continue
		}
		t.Pos = at.Pos
		t.loc, t.Exp = at.loc, at.Exp
		t.synthesize(locStringified)
		pragma = append(pragma, t)
	}
	if err := handlePragma(at.PpToken, pragma); err != nil {
		return nil, nil, err
	}
	if onceDirective(pragma) {
		p.markOnce(p.current)
	}
	return pending, pragmaMarker(at.PpToken, pragma), nil
}

// pragmaMarker retains only pragmas with parser-visible lexical semantics.
func pragmaMarker(at PpToken, args []PpToken) *PpToken {
	if len(args) > 0 && args[0].Text == "pack" {
		var b strings.Builder
		for _, t := range args[1:] {
			b.WriteString(t.Text)
		}
		return &PpToken{Kind: ppPragma, Text: packMarker, spelling: b.String(), Pos: at.Pos, loc: at.loc, Exp: at.Exp, flags: locSynthesized | locBuiltin}
	}
	if len(args) == 3 && args[0].Text == "STDC" && (args[1].Text == "FENV_ACCESS" || args[1].Text == "FENV_ROUND") {
		return &PpToken{Kind: ppPragma, Text: args[2].Text, Pos: at.Pos, loc: at.loc, Exp: at.Exp, flags: locSynthesized | locBuiltin}
	}
	return nil
}

// onceDirective reports whether the pragma tokens are exactly "once".
func onceDirective(args []PpToken) bool { return len(args) == 1 && args[0].Text == "once" }

type packEntry struct {
	id    string
	limit uint8
}

// applyPackPragmas removes the #pragma pack markers and stamps every struct
// and union keyword with the limit in effect where it occurs: pack(n) limits
// member alignment to n bytes (1, 2, 4, 8 or 16), pack() restores natural
// alignment, and push and pop save and restore the limit, optionally labelled
// by an identifier. A malformed pack pragma is ignored with a warning, as
// gcc does. The limit is global across included files.
func (p *preprocessor) applyPackPragmas(tokens []PpToken) []PpToken {
	var limit uint8
	var stack []packEntry
	out := tokens[:0]
	number := func(s string) (uint8, bool) {
		switch s {
		case "1", "2", "4", "8", "16":
			n, _ := strconv.Atoi(s)
			return uint8(n), true
		}
		return 0, false
	}
	for _, t := range tokens {
		switch {
		case t.Kind == ppPragma && t.Text == packMarker:
			arg := t.spelling
			if arg == "" {
				break
			}
			if len(arg) < 2 || arg[0] != '(' || arg[len(arg)-1] != ')' {
				p.warningf(t.Pos, "#pragma pack requires parentheses; ignored")
				break
			}
			parts := strings.Split(arg[1:len(arg)-1], ",")
			switch {
			case len(parts) == 1 && parts[0] == "":
				limit = 0
			case len(parts) == 1 && parts[0] != "push" && parts[0] != "pop":
				if n, ok := number(parts[0]); ok {
					limit = n
				} else {
					p.warningf(t.Pos, "invalid #pragma pack value %q; ignored", parts[0])
				}
			default:
				if parts[0] != "push" && parts[0] != "pop" {
					p.warningf(t.Pos, "malformed #pragma pack; ignored")
					break
				}
				id, value, hasValue := "", uint8(0), false
				bad := len(parts) > 3
				for _, rest := range parts[1:] {
					if n, ok := number(rest); ok && !hasValue {
						value, hasValue = n, true
					} else if rest != "" && !hasValue && id == "" && isIdentifierText(rest) {
						id = rest
					} else {
						bad = true
					}
				}
				if bad {
					p.warningf(t.Pos, "malformed #pragma pack; ignored")
					break
				}
				if parts[0] == "push" {
					stack = append(stack, packEntry{id, limit})
					if hasValue {
						limit = value
					}
				} else {
					at := len(stack) - 1
					if id != "" {
						for at >= 0 && stack[at].id != id {
							at--
						}
					}
					if at >= 0 {
						limit, stack = stack[at].limit, stack[:at]
					}
					if hasValue {
						limit = value
					}
				}
			}
			continue
		case t.Kind == ppIdentifier && (t.Text == "struct" || t.Text == "union"):
			t.pack = limit
		}
		out = append(out, t)
	}
	return out
}

func isIdentifierText(s string) bool {
	for i, r := range s {
		if !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || i > 0 && r >= '0' && r <= '9') {
			return false
		}
	}
	return s != ""
}
