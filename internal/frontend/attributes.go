package frontend

import "strings"

// cAttribute records an attribute after its balanced argument clause has been
// checked. Unsupported implementation-prefixed attributes are ignored.
//
// Standard attributes carry their standard name and an empty prefix. The
// implementation attributes nyancc knows keep their prefix: "nyancc" or "gnu" for
// cleanup, "nyancc" for scope and defer. GNU attributes with a standard
// counterpart (deprecated, noreturn, unused, fallthrough) are mapped onto the
// standard name with gnu set; they are advisory, so a position where the
// standard attribute would be refused simply ignores them, as gcc does.
type cAttribute struct {
	name    string
	prefix  string
	gnu     bool // Spelled with [[gnu::...]] or __attribute__.
	asGNU   bool // Spelled with __attribute__.
	pos     SourcePosition
	tok     PpToken   // The attribute name token: its loc and expansion record locate macro-built attributes.
	args    []PpToken // Balanced argument tokens without the parentheses.
	message string    // optional string argument of deprecated and nodiscard
}

// display is the spelling used in diagnostics.
func (a cAttribute) display() string {
	if a.prefix != "" {
		return a.prefix + "::" + a.name
	}
	return a.name
}

func (a cAttribute) isCleanup() bool { return a.name == "cleanup" && a.prefix != "" }
func (a cAttribute) isScope() bool   { return a.name == "scope" && a.prefix == "nyancc" }
func (a cAttribute) isDefer() bool   { return a.name == "defer" && a.prefix == "nyancc" }

// The async-signal-safety attributes (docs/DESIGN-unwind.md 2.4). They apply
// to functions: [[nyancc::signal_handler]] marks a function as a signal handler,
// [[nyancc::async_signal_safe]] is the user's assertion that a function may be
// called from one, [[nyancc::async_signal_unsafe]] says it may not. The
// __attribute__ spellings are nyancc_signal_handler, nyancc_async_signal_safe and
// nyancc_async_signal_unsafe.
func isSignalAttributeName(name string) bool {
	return name == "signal_handler" || name == "async_signal_safe" || name == "async_signal_unsafe"
}

func (a cAttribute) isSignal() bool { return a.prefix == "nyancc" && isSignalAttributeName(a.name) }

// [[nyancc::go_abi]] (__attribute__((nyancc_go_abi))) says that a function's body is
// lowered with the Go ABI: it runs on the goroutine stack and reaches C
// functions through cross-calls (docs/STUDY-go-abi.md, go_abi.go).
func (a cAttribute) isGoABI() bool { return a.prefix == "nyancc" && a.name == "go_abi" }

// goABIAttribute returns the first go_abi attribute of the lists.
func goABIAttribute(lists ...[]cAttribute) *cAttribute {
	for _, list := range lists {
		for i := range list {
			if list[i].isGoABI() {
				return &list[i]
			}
		}
	}
	return nil
}

type attributeContext int

const (
	attributeDeclaration attributeContext = iota
	attributeFunction
	attributeStatement
	attributeLabel
	attributeType
	attributePointer
	attributeFunctionType
	attributeFallthrough
)

// gnuIgnoredAttributes are accepted and dropped: they only steer code
// generation, diagnostics or optimisation, which nyancc does not model.
var gnuIgnoredAttributes = map[string]bool{
	"noinline": true, "always_inline": true, "gnu_inline": true, "artificial": true, "flatten": true,
	"used": true, "format": true, "format_arg": true, "nonnull": true, "returns_nonnull": true,
	"returns_twice": true, "cold": true, "hot": true, "const": true, "pure": true, "malloc": true,
	"warn_unused_result": true, "warn_unused": true, "unavailable": true, "may_alias": true, "noclone": true, "nothrow": true,
	"leaf": true, "sentinel": true, "alloc_size": true, "alloc_align": true, "assume_aligned": true,
	"access": true, "no_instrument_function": true, "no_sanitize": true, "no_sanitize_address": true,
	"no_sanitize_thread": true, "no_sanitize_undefined": true, "optimize": true, "target": true,
	"noipa": true, "nocf_check": true, "stack_protect": true, "externally_visible": true,
	"error": true, "warning": true, "designated_init": true, "no_reorder": true, "no_split_stack": true,
	"unsequenced": true, "reproducible": true, "copy": true, "tainted_args": true,
	"patchable_function_entry": true, "zero_call_used_regs": true, "no_icf": true,
	"no_stack_limit": true, "simd": true, "symver": true, "retain": true, "noplt": true,
	"fd_arg": true, "fd_arg_read": true, "fd_arg_write": true, "null_terminated_string_arg": true,
	"nonstring": true, "scalar_storage_order": true, "no_profile_instrument_function": true,
	"no_address_safety_analysis": true, "ms_abi": true, "sysv_abi": true, "regparm": true,
}

// gnuUnsupportedAttributes change layout, linkage or code semantics that nyancc
// does not implement. Accepting them silently would miscompile, so they are
// refused with a clear message.
var gnuUnsupportedAttributes = map[string]bool{
	"aligned": true, "packed": true, "weak": true, "alias": true, "constructor": true,
	"destructor": true, "section": true, "visibility": true, "mode": true,
	"vector_size": true, "transparent_union": true, "ifunc": true, "naked": true,
	"weakref": true, "common": true, "nocommon": true, "tls_model": true, "selectany": true,
	"dllimport": true, "dllexport": true, "interrupt": true, "interrupt_handler": true,
	"ms_struct": true, "gcc_struct": true, "cleanup_unused": true,
}

// gnuMappedAttributes have a standard counterpart.
var gnuMappedAttributes = map[string]string{
	"deprecated": "deprecated", "noreturn": "noreturn", "unused": "maybe_unused", "fallthrough": "fallthrough",
}

// knownImplementationAttribute reports whether __has_c_attribute and
// __has_attribute should say that nyancc understands the (prefix, name) pair.
func knownImplementationAttribute(prefix, name string) bool {
	prefix, name = standardAttributeName(prefix), standardAttributeName(name)
	switch prefix {
	case "nyancc":
		return name == "cleanup" || name == "scope" || name == "defer" || name == "go_abi" || isSignalAttributeName(name)
	case "gnu":
		if name == "cleanup" || gnuIgnoredAttributes[name] || name == "nyancc_go_abi" || strings.HasPrefix(name, "nyancc_") && isSignalAttributeName(name[len("nyancc_"):]) {
			return true
		}
		_, mapped := gnuMappedAttributes[name]
		return mapped
	}
	return false
}

func (p *intParser) startsAttribute() bool {
	if p.at < len(p.tokens) && p.tokens[p.at].Kind == ppIdentifier {
		if name := p.tokens[p.at].Text; name == "__attribute__" || name == "__attribute" {
			return p.at+2 < len(p.tokens) && p.tokens[p.at+1].Text == "(" && p.tokens[p.at+2].Text == "("
		}
	}
	return p.peek() == "[" && p.at+1 < len(p.tokens) && p.tokens[p.at+1].Text == "["
}

func standardAttributeName(name string) string {
	if strings.HasPrefix(name, "__") && strings.HasSuffix(name, "__") && len(name) > 4 {
		return name[2 : len(name)-2]
	}
	return name
}

// attributeArguments consumes a balanced parenthesised argument clause whose
// opening parenthesis is the current token and returns the tokens inside.
func (p *intParser) attributeArguments() ([]PpToken, error) {
	p.at++
	start := p.at
	stack := []string{")"}
	for len(stack) > 0 {
		if p.at >= len(p.tokens) {
			return nil, p.Errorf("unterminated attribute argument")
		}
		t := p.peek()
		switch t {
		case "(":
			stack = append(stack, ")")
		case "[":
			stack = append(stack, "]")
		case "{":
			stack = append(stack, "}")
		case ")", "]", "}":
			if t != stack[len(stack)-1] {
				return nil, p.Errorf("unbalanced attribute argument")
			}
			stack = stack[:len(stack)-1]
		}
		p.at++
	}
	return p.tokens[start : p.at-1], nil
}

// attributeSpecifiers parses a sequence of [[...]] and __attribute__((...))
// groups. Both spellings produce the same cAttribute values.
func (p *intParser) attributeSpecifiers() ([]cAttribute, error) {
	var attrs []cAttribute
	for p.startsAttribute() {
		if p.peek() != "[" {
			if err := p.gnuAttributeGroup(&attrs); err != nil {
				return nil, err
			}
			continue
		}
		p.at += 2
		for {
			if p.peek() == "]" {
				break
			}
			if p.peek() == "," {
				p.at++
				continue
			}
			if p.at >= len(p.tokens) || p.tokens[p.at].Kind != ppIdentifier {
				return nil, p.Errorf("expected attribute identifier")
			}
			tok := p.tokens[p.at]
			pos, name := p.Position(), p.peek()
			p.at++
			prefix := ""
			if p.peek() == "::" {
				prefix = standardAttributeName(name)
				p.at++
				if p.at >= len(p.tokens) || p.tokens[p.at].Kind != ppIdentifier {
					return nil, p.Errorf("expected attribute identifier after ::")
				}
				tok = p.tokens[p.at]
				name = p.peek()
				p.at++
			}
			var args []PpToken
			hasArgs := p.peek() == "("
			if hasArgs {
				var err error
				if args, err = p.attributeArguments(); err != nil {
					return nil, err
				}
			}
			if err := p.addAttribute(&attrs, prefix, name, tok, pos, args, hasArgs, false); err != nil {
				return nil, err
			}
			if p.peek() != "," && p.peek() != "]" {
				return nil, p.Errorf("expected comma or ]] in attribute list")
			}
		}
		p.at++
		if err := p.expect("]"); err != nil {
			return nil, err
		}
	}
	return attrs, nil
}

// gnuAttributeGroup parses __attribute__((a, b(args), ...)). Names may be
// keywords (const) and may use the __name__ spelling.
func (p *intParser) gnuAttributeGroup(attrs *[]cAttribute) error {
	p.at += 3
	for {
		if p.peek() == ")" {
			break
		}
		if p.peek() == "," {
			p.at++
			continue
		}
		if p.at >= len(p.tokens) || p.tokens[p.at].Kind != ppIdentifier {
			return p.Errorf("expected attribute name")
		}
		tok := p.tokens[p.at]
		pos, name := p.Position(), p.peek()
		p.at++
		var args []PpToken
		hasArgs := p.peek() == "("
		if hasArgs {
			var err error
			if args, err = p.attributeArguments(); err != nil {
				return err
			}
		}
		if err := p.addAttribute(attrs, "gnu", name, tok, pos, args, hasArgs, true); err != nil {
			return err
		}
		if p.peek() != "," && p.peek() != ")" {
			return p.Errorf("expected comma or )) in attribute list")
		}
	}
	p.at++
	return p.expect(")")
}

// addAttribute classifies one parsed attribute and appends it when nyancc keeps
// it. gnuSyntax marks the __attribute__ spelling, whose unprefixed names
// belong to the gnu namespace.
func (p *intParser) addAttribute(attrs *[]cAttribute, prefix, name string, tok PpToken, pos SourcePosition, args []PpToken, hasArgs, gnuSyntax bool) error {
	name = standardAttributeName(name)
	if prefix == "" {
		switch name {
		case "deprecated", "fallthrough", "maybe_unused", "nodiscard", "noreturn", "_Noreturn", "unsequenced", "reproducible":
		default:
			return pos.Errorf("unknown standard attribute %q", name)
		}
		if name == "deprecated" || name == "nodiscard" {
			if hasArgs {
				if len(args) == 0 {
					return pos.Errorf("%s attribute requires a string literal", name)
				}
				for _, arg := range args {
					if arg.Kind != ppString {
						return pos.Errorf("%s attribute requires a string literal", name)
					}
				}
			}
		} else if hasArgs {
			return pos.Errorf("%s attribute does not accept arguments", name)
		}
		*attrs = append(*attrs, cAttribute{name: name, pos: pos, tok: tok, args: args, message: attributeMessage(args, p.target)})
		return nil
	}
	prefix = standardAttributeName(prefix)
	switch prefix {
	case "nyancc", "gnu":
	default:
		return nil // Unknown vendor attributes are ignored.
	}
	attr := cAttribute{name: name, prefix: prefix, gnu: prefix == "gnu", asGNU: gnuSyntax, pos: pos, tok: tok, args: args}
	switch {
	case name == "cleanup":
		if !hasArgs || len(args) != 1 || args[0].Kind != ppIdentifier || isCKeyword(args[0].Text) {
			return p.attributeErrorf(tok, "%s attribute requires a function identifier argument", attr.display())
		}
	case prefix == "nyancc" && (name == "scope" || name == "defer" || name == "go_abi" || isSignalAttributeName(name)):
		if hasArgs {
			return p.attributeErrorf(tok, "%s attribute does not accept arguments", attr.display())
		}
	case prefix == "nyancc":
		return nil
	default: // gnu
		if name == "nyancc_go_abi" {
			if hasArgs {
				return p.attributeErrorf(tok, "%s attribute does not accept arguments", name)
			}
			attr.name, attr.prefix, attr.gnu = "go_abi", "nyancc", false
			break
		}
		if strings.HasPrefix(name, "nyancc_") && isSignalAttributeName(name[len("nyancc_"):]) {
			if hasArgs {
				return p.attributeErrorf(tok, "%s attribute does not accept arguments", name)
			}
			attr.name, attr.prefix, attr.gnu = name[len("nyancc_"):], "nyancc", false
			break
		}
		if gnuUnsupportedAttributes[name] {
			return p.attributeErrorf(tok, "unsupported attribute '%s'; nyancc does not implement it", name)
		}
		std, mapped := gnuMappedAttributes[name]
		if !mapped {
			return nil // Harmless or unknown: ignored.
		}
		attr.name = std
		if std == "deprecated" {
			if len(args) == 1 && args[0].Kind == ppString {
				attr.message = attributeMessage(args, p.target)
			}
		} else if hasArgs && len(args) != 0 {
			return nil
		}
	}
	*attrs = append(*attrs, attr)
	return nil
}

// attributeErrorf reports an attribute problem at the attribute and, when it
// was produced by a macro, names the expansion.
func (p *intParser) attributeErrorf(tok PpToken, format string, args ...any) error {
	return p.tokenErrorf(tok, format, args...)
}

// splitCleanup separates the cleanup attributes of a list. A declaration site
// that supports cleanup takes them out before validating the rest; every other
// site sees them in validateAttributes, which refuses them.
func splitCleanup(attrs []cAttribute) (cleanups, rest []cAttribute) {
	for _, a := range attrs {
		if a.isCleanup() {
			cleanups = append(cleanups, a)
		} else {
			rest = append(rest, a)
		}
	}
	return cleanups, rest
}

func validateAttributes(attrs []cAttribute, context attributeContext) error {
	for _, a := range attrs {
		allowed := false
		if a.isCleanup() {
			return a.tok.Pos.Errorf("%s attribute applies only to automatic block-scope objects and function parameters%s", a.display(), a.tok.ExpansionNote())
		}
		if a.prefix != "" && !a.gnu {
			switch {
			case a.isScope(), a.isDefer():
				allowed = context == attributeStatement
			case a.isSignal():
				allowed = context == attributeFunction
			case a.isGoABI():
				if context != attributeFunction {
					return a.tok.Pos.Errorf("%s attribute applies only to function declarations and definitions%s", a.display(), a.tok.ExpansionNote())
				}
				allowed = true
			}
		} else {
			switch a.name {
			case "maybe_unused":
				allowed = context == attributeDeclaration || context == attributeFunction || context == attributeLabel || context == attributeType
			case "deprecated":
				allowed = context == attributeDeclaration || context == attributeFunction || context == attributeType
			case "nodiscard":
				allowed = context == attributeFunction || context == attributeType
			case "noreturn", "_Noreturn":
				allowed = context == attributeFunction
			case "fallthrough":
				allowed = context == attributeFallthrough
			case "unsequenced", "reproducible":
				allowed = context == attributeFunctionType
			}
			if !allowed && a.gnu {
				// GNU spellings of advisory attributes are ignored where the
				// standard attribute would be refused, as gcc does.
				continue
			}
		}
		if !allowed {
			return a.tok.Pos.Errorf("%s attribute is not permitted here%s", a.display(), a.tok.ExpansionNote())
		}
	}
	return nil
}

func validateDeclaratorAttributes(attrs []cAttribute, typ CType, typedef bool) error {
	context := attributeDeclaration
	if typ.IsFunction() && !typedef {
		context = attributeFunction
	}
	return validateAttributes(attrs, context)
}

func hasNoReturnAttribute(attrs []cAttribute) bool {
	for _, a := range attrs {
		if a.name == "noreturn" || a.name == "_Noreturn" {
			return true
		}
	}
	return false
}

func replaceAttributeQueries(tokens []PpToken, gnu bool) ([]PpToken, error) {
	result := tokens[:0]
	for i := 0; i < len(tokens); i++ {
		token := tokens[i]
		if token.Kind == ppIdentifier && token.Text == "__has_builtin" {
			// __has_builtin(name): 1 for a built-in this implementation has
			// in the current mode (GNU built-ins only under -std=gnu23).
			if i+3 >= len(tokens) || tokens[i+1].Text != "(" || tokens[i+2].Kind != ppIdentifier || tokens[i+3].Text != ")" {
				return nil, token.Pos.Errorf("__has_builtin requires a parenthesized identifier")
			}
			name := tokens[i+2].Text
			i += 3
			token.Kind, token.Text = PpNumber, "0"
			token.synthesize(locBuiltin)
			if hasBuiltin(name, gnu) {
				token.Text = "1"
			}
			result = append(result, token)
			continue
		}
		gnuQuery := token.Kind == ppIdentifier && token.Text == "__has_attribute"
		if token.Kind != ppIdentifier || (token.Text != "__has_c_attribute" && !gnuQuery) {
			result = append(result, token)
			continue
		}
		if i+3 >= len(tokens) || tokens[i+1].Text != "(" || tokens[i+2].Kind != ppIdentifier {
			return nil, token.Pos.Errorf("%s requires a parenthesized attribute token", token.Text)
		}
		name, prefix := tokens[i+2].Text, ""
		i += 3
		if tokens[i].Text == "::" && i+2 < len(tokens) && tokens[i+1].Kind == ppIdentifier {
			prefix, name = name, tokens[i+1].Text
			i += 2
		}
		if tokens[i].Text != ")" {
			return nil, token.Pos.Errorf("invalid %s operand", token.Text)
		}
		token.Kind, token.Text = PpNumber, "0"
		token.synthesize(locBuiltin)
		switch {
		case prefix != "":
			if knownImplementationAttribute(prefix, name) {
				token.Text = "1"
			}
		case gnuQuery:
			if knownImplementationAttribute("gnu", name) {
				token.Text = "1"
			}
		default:
			// Every standard attribute reports 202311L (N3220 6.7.13.2 to 6.7.13.8;
			// Annex M lists the earlier values).
			switch standardAttributeName(name) {
			case "deprecated", "maybe_unused", "fallthrough", "nodiscard", "noreturn", "_Noreturn", "unsequenced", "reproducible":
				token.Text = "202311L"
			}
		}
		result = append(result, token)
	}
	return result, nil
}
