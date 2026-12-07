package frontend

// Parser side of the async-signal-safety guard (docs/DESIGN-unwind.md 2.4):
// the attributes of a function and the position of a call.

// SignalAttributes are the async-signal-safety attributes found on the
// declarations of one function. A token is kept for each so diagnostics can
// point at the attribute, also when a macro built it.
type SignalAttributes struct {
	Handler, Safe, Unsafe *PpToken
}

func (s SignalAttributes) Any() bool { return s.Handler != nil || s.Safe != nil || s.Unsafe != nil }

// CallSite says where a call was written: the callee's name for a call of an
// identifier, the opening parenthesis otherwise. The token also carries the
// macro expansions the call came out of.
type CallSite struct {
	tok PpToken
}

func (c *CallSite) Position() SourcePosition {
	if c == nil {
		return SourcePosition{}
	}
	return c.tok.Pos
}

func (c *CallSite) Note() string {
	if c == nil {
		return ""
	}
	return c.tok.ExpansionNote()
}

// callSiteAt is called just after the "(" of a call was consumed.
func (p *intParser) callSiteAt(bare bool) *CallSite {
	at := p.at - 1
	if bare && at > 0 {
		at--
	}
	if at < 0 || at >= len(p.tokens) {
		return nil
	}
	return &CallSite{tok: p.tokens[at]}
}

// noteSignalAttributes records the attributes of a function declaration. A
// function cannot be both safe and unsafe.
func (p *intParser) noteSignalAttributes(decl *IntFunctionDecl, lists ...[]cAttribute) error {
	for _, list := range lists {
		for _, a := range list {
			if !a.isSignal() {
				continue
			}
			tok := a.tok
			switch a.name {
			case "signal_handler":
				decl.Signal.Handler = &tok
			case "async_signal_safe":
				decl.Signal.Safe = &tok
			case "async_signal_unsafe":
				decl.Signal.Unsafe = &tok
			}
			if decl.Signal.Safe != nil && decl.Signal.Unsafe != nil {
				return p.tokenErrorf(tok, "%q cannot be both nyancc::async_signal_safe and nyancc::async_signal_unsafe", decl.Name)
			}
		}
	}
	return nil
}
