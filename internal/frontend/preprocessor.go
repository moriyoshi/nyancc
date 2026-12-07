package frontend

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

type macroDefinition struct {
	function       bool
	variadic       bool
	params         []string
	paramSpellings []string
	replacement    []PpToken
	pos            SourcePosition // Where #define named it (zero for predefined macros).
}

type macroTable map[string]macroDefinition

type expansionToken struct {
	PpToken
	hidden hideSet // Immutable for an individual token.
}

// PreprocessSource selects conditional groups and expands macros in active text.
func PreprocessSource(source string) ([]PpToken, error) {
	return PreprocessSourceWithOptions(source, SourceOptions{})
}

func PreprocessSourceWithOptions(source string, options SourceOptions) ([]PpToken, error) {
	return PreprocessSourceForTarget(source, options, HostTarget())
}

func PreprocessSourceForTarget(source string, options SourceOptions, target Target) (tokens []PpToken, err error) {
	defer recoverCanceled(&err)
	tokens, _, err = PreprocessSourceMap(source, options, target)
	return tokens, err
}

// PreprocessSourceMap is preprocessSourceForTarget that also returns the file
// table, which turns each token's loc into a physical file, line and column
// and into the exact source bytes.
func PreprocessSourceMap(source string, options SourceOptions, target Target) (tokens []PpToken, files *sourceMap, err error) {
	defer recoverCanceled(&err)
	if limit := options.sourceLimit(); int64(len(source)) > limit {
		return nil, nil, fmt.Errorf("source is larger than %d bytes", limit)
	}
	if memoCrossCheck != nil {
		return memoCrossCheck(source, options, target)
	}
	return preprocessSourceMemo(source, options, target, newMacroMemo())
}

// preprocessSourceMemo is PreprocessSourceMap with the object-like macro
// template cache supplied by the caller; nil turns it off (macro_memo.go).
func preprocessSourceMemo(source string, options SourceOptions, target Target, memo *macroMemo) ([]PpToken, *sourceMap, error) {
	now := options.Time
	if now.IsZero() {
		now = time.Now()
	}
	macros := make(macroTable)
	hosted := "0"
	if options.Hosted {
		hosted = "1"
	}
	macros["__STDC_HOSTED__"] = macroDefinition{replacement: []PpToken{builtinToken(PpNumber, hosted)}}
	if !options.GNU {
		// As gcc's -std=c23: the headers (bundled and glibc's) then declare
		// only the ISO names unless a feature test macro asks for more.
		macros["__STRICT_ANSI__"] = macroDefinition{replacement: []PpToken{builtinToken(PpNumber, "1")}}
	}
	switch target.LongDouble {
	case LongDoubleX87:
		macros["__NYANCC_LONG_DOUBLE_X87__"] = macroDefinition{replacement: []PpToken{builtinToken(PpNumber, "1")}}
	case LongDoubleBinary128:
		macros["__NYANCC_LONG_DOUBLE_BINARY128__"] = macroDefinition{replacement: []PpToken{builtinToken(PpNumber, "1")}}
	}
	if TargetPlainChar(target).Unsigned {
		macros["__NYANCC_CHAR_UNSIGNED__"] = macroDefinition{replacement: []PpToken{builtinToken(PpNumber, "1")}}
	}
	if target.WCharLong {
		macros["__NYANCC_WCHAR_LONG__"] = macroDefinition{replacement: []PpToken{builtinToken(PpNumber, "1")}}
	}
	if targetWideChar(target).Unsigned {
		macros["__NYANCC_WCHAR_UNSIGNED__"] = macroDefinition{replacement: []PpToken{builtinToken(PpNumber, "1")}}
	}
	for _, m := range headerMacros(target) {
		macros[m.name] = platformMacroDefinition(m.value)
	}
	if !options.NoPlatformMacros {
		macros.definePlatform(target)
	}
	macros["__DATE__"] = macroDefinition{replacement: []PpToken{builtinToken(ppString, strconv.Quote(now.Format("Jan _2 2006")))}}
	macros["__TIME__"] = macroDefinition{replacement: []PpToken{builtinToken(ppString, strconv.Quote(now.Format("15:04:05")))}}
	p := preprocessor{macros: macros, options: options, target: target, files: &sourceMap{}, memo: memo, check: checkpoint{ctx: options.Context}}
	if options.GNU {
		if err := p.applyMacroOptions(gnuBuiltinMacros(target)); err != nil {
			return nil, nil, err
		}
	}
	if err := p.applyMacroOptions(options.Macros); err != nil {
		return nil, nil, err
	}
	var forced []PpToken
	for _, name := range options.ForcedIncludes {
		if strings.ContainsAny(name, "\"\n\r\\") {
			return nil, nil, fmt.Errorf("-include %q: invalid file name", name)
		}
		saved := p.current
		part, err := p.file("#include \""+name+"\"\n", "<command line>", 0)
		p.current = saved
		if err != nil {
			return nil, nil, fmt.Errorf("-include %s: %w", name, err)
		}
		forced = append(forced, part[:len(part)-1]...)
	}
	tokens, err := p.file(source, options.Name, 0)
	if err != nil {
		return nil, nil, err
	}
	if len(forced) != 0 {
		tokens = append(forced, tokens...)
	}
	if limit := options.MaxTokens; limit > 0 && len(tokens) > limit {
		return nil, nil, fmt.Errorf("too many preprocessing tokens (more than %d)", limit)
	}
	tokens = p.applyPackPragmas(tokens)
	p.files.macros = p.macros
	for i := range tokens {
		if tokens[i].Kind == ppPunctuator {
			tokens[i].Text = canonicalPunctuator(tokens[i].Text)
		}
		for e := tokens[i].Exp; e != nil && e.files == nil; e = e.parent {
			e.files = p.files
		}
	}
	return tokens, p.files, nil
}

// builtinToken is a token whose spelling the preprocessor made up.
func builtinToken(kind PpKind, text string) PpToken {
	return PpToken{Kind: kind, Text: text, flags: locSynthesized | locBuiltin}
}

func (p *preprocessor) file(source, name string, depth int) ([]PpToken, error) {
	p.current = name
	logicalName := name
	if logicalName == "" {
		logicalName = "<stdin>"
	}
	if p.files == nil {
		p.files = &sourceMap{}
	}
	tokens, err := lexSourceFileWarn(source, p.files.add(logicalName, source), func(pos SourcePosition) {
		pos.Name = logicalName
		p.warningf(pos, "backslash-newline at end of file")
	}, &p.check)
	if err != nil {
		return nil, fmt.Errorf("%s:%w", logicalName, err)
	}
	lineOffset := 0
	var output []PpToken
	chunk := 0
	active := true
	var groups []conditionalGroup
	for start := 0; tokens[start].Kind != PpEOF; {
		p.check.tick()
		end := start
		for tokens[end].Kind != PpNewline && tokens[end].Kind != PpEOF {
			end++
		}
		physicalNextLine := tokens[end].Pos.Line + 1
		for i := start; i <= end && tokens[i].Kind != PpEOF; i++ {
			tokens[i].Pos.Line += lineOffset
			tokens[i].Pos.Name = logicalName
		}
		if end > start && (tokens[start].Text == "#" || tokens[start].Text == "%:") {
			if active {
				output, err = p.expandText(output, tokens[chunk:start])
				if err != nil {
					return nil, err
				}
			}
			directive := tokens[start+1 : end]
			if active {
				for _, token := range directive {
					if token.flags&locFormSpace != 0 {
						return nil, token.Pos.Errorf("form feed or vertical tab in a preprocessing directive")
					}
				}
			}
			// Definitions validate their own lists. An #elif is checked only if
			// its condition is evaluated, even when the preceding group was active.
			checkDirective := active && len(directive) != 0
			if checkDirective {
				switch directive[0].Text {
				case "define", "elif", "elifdef", "elifndef":
					checkDirective = false
				}
			}
			if checkDirective {
				if err := rejectVariadicIdentifiers(directive); err != nil {
					return nil, err
				}
			}
			if active && len(directive) > 0 && directive[0].Text == "include" {
				var included []PpToken
				included, err = p.include(directive[0], directive[1:], name, depth)
				output = append(output, included...)
			} else if active && len(directive) > 0 && directive[0].Text == "pragma" {
				err = handlePragma(directive[0], directive[1:])
				if err == nil && onceDirective(directive[1:]) {
					p.markOnce(name)
				}
				if err == nil {
					if marker := pragmaMarker(directive[0], directive[1:]); marker != nil {
						output = append(output, *marker)
					}
				}
			} else if active && len(directive) > 0 && directive[0].Text == "line" {
				var next int
				next, logicalName, err = p.lineDirective(directive, logicalName)
				if err == nil {
					lineOffset = next - physicalNextLine
				}
			} else if active && len(directive) > 0 && directive[0].Text == "embed" {
				var embedded []PpToken
				embedded, err = p.embed(directive[0], directive[1:], name)
				p.warnDelimitedLiteralEscapes(embedded)
				output = append(output, embedded...)
			} else if active && len(directive) > 0 && directive[0].Text == "warning" {
				var message strings.Builder
				for _, token := range directive[1:] {
					if token.Space && message.Len() > 0 {
						message.WriteByte(' ')
					}
					message.WriteString(token.Text)
				}
				p.warningf(directive[0].Pos, "#warning %s", message.String())
			} else {
				active, err = p.conditionalDirective(directive, active, &groups, name)
			}
			if err != nil {
				return nil, err
			}
			if tokens[end].Kind == PpNewline {
				output = append(output, tokens[end])
				chunk = end + 1
			} else {
				chunk = end
			}
		} else if active {
			if err := rejectVariadicIdentifiers(tokens[start:end]); err != nil {
				return nil, err
			}
		}
		if tokens[end].Kind == PpEOF {
			break
		}
		start = end + 1
	}
	tokens[len(tokens)-1].Pos.Line += lineOffset
	tokens[len(tokens)-1].Pos.Name = logicalName
	if len(groups) != 0 {
		return nil, groups[len(groups)-1].pos.Errorf("unterminated conditional group")
	}
	if active {
		output, err = p.expandText(output, tokens[chunk:len(tokens)-1])
		if err != nil {
			return nil, err
		}
	}
	return append(output, tokens[len(tokens)-1]), nil
}

func (p *preprocessor) warningf(pos SourcePosition, format string, args ...any) {
	message := pos.Errorf(format, args...).Error()
	if p.options.Warning != nil {
		p.options.Warning(message)
	} else {
		fmt.Fprintln(os.Stderr, message)
	}
}

func (p *preprocessor) expandText(output, tokens []PpToken) ([]PpToken, error) {
	start := len(output)
	output, err := p.expandChunk(output, tokens)
	if err == nil {
		if limit := p.options.MaxMacroExpansion; limit > 0 && len(output)-start-len(tokens) > limit {
			return nil, p.limitPos(tokens).Errorf("macro expansion is too large (grew by more than %d tokens)", limit)
		}
		if limit := p.options.MaxTokens; limit > 0 && len(output) > limit {
			return nil, p.limitPos(tokens).Errorf("too many preprocessing tokens (more than %d)", limit)
		}
		p.warnDelimitedLiteralEscapes(output[start:])
	}
	return output, err
}

// N3220 6.10.5p5 permits these identifiers only in the replacement list of
// a variadic function-like macro. Check source tokens before macro expansion.
func rejectVariadicIdentifiers(tokens []PpToken) error {
	for i := 0; i < len(tokens); i++ {
		token := tokens[i]
		// Direct angle header names in resource queries are header-name
		// tokens, even though the lexer assembles them later during expansion.
		if token.Kind == ppIdentifier && (token.Text == "__has_include" || token.Text == "__has_embed") && i+2 < len(tokens) && tokens[i+1].Text == "(" && tokens[i+2].Text == "<" {
			for j := i + 3; j < len(tokens); j++ {
				if tokens[j].Text == ">" {
					i = j
					break
				}
			}
		}
		if token.Kind == ppIdentifier && (token.Text == "__VA_ARGS__" || token.Text == "__VA_OPT__") {
			return token.Pos.Errorf("%s may occur only in a variadic macro replacement list", token.Text)
		}
	}
	return nil
}

func predefinedLocation(name string) bool { return name == "__LINE__" || name == "__FILE__" }

func predefinedMacro(name string) bool {
	switch name {
	case "__DATE__", "__TIME__", "__STDC__", "__STDC_VERSION__", "__STDC_HOSTED__", "__STDC_UTF_16__", "__STDC_UTF_32__", "__has_include", "__has_embed", "__has_c_attribute", "__has_attribute", "__has_builtin", "__STDC_EMBED_NOT_FOUND__", "__STDC_EMBED_FOUND__", "__STDC_EMBED_EMPTY__", "__STDC_IEC_60559_BFP__", "__STDC_IEC_559__":
		return true
	}
	return predefinedLocation(name)
}

// C23 6.10.10.1 reserves the conditionally defined names even when the
// implementation does not define them. Keep this separate from the test for
// whether a predefined macro exists in a #if expression.
func reservedPredefinedMacro(name string) bool {
	if predefinedMacro(name) {
		return true
	}
	switch name {
	case "defined", "__STDC_ISO_10646__", "__STDC_MB_MIGHT_NEQ_WC__",
		"__STDC_ANALYZABLE__", "__STDC_IEC_60559_BFP__", "__STDC_IEC_559__",
		"__STDC_IEC_60559_DFP__", "__STDC_IEC_60559_COMPLEX__", "__STDC_IEC_60559_TYPES__",
		"__STDC_IEC_559_COMPLEX__", "__STDC_LIB_EXT1__", "__STDC_NO_ATOMICS__",
		"__STDC_NO_COMPLEX__", "__STDC_NO_THREADS__", "__STDC_NO_VLA__":
		return true
	}
	return false
}

func (p *preprocessor) lineDirective(directive []PpToken, currentName string) (int, string, error) {
	args, err := p.expandChunk(nil, directive[1:])
	if err != nil {
		return 0, currentName, err
	}
	bad := func(reason string) (int, string, error) {
		return 0, currentName, directive[0].Pos.Errorf("invalid #line directive: %s", reason)
	}
	if len(args) < 1 || args[0].Kind != PpNumber || args[0].Text == "" {
		return bad("expected a digit sequence")
	}
	if len(args) > 2 {
		return bad("unexpected tokens after the file name")
	}
	var digits strings.Builder
	for i, c := range args[0].Text {
		if c >= '0' && c <= '9' {
			digits.WriteRune(c)
		} else if c != '\'' || i == 0 || i+1 == len(args[0].Text) ||
			args[0].Text[i-1] < '0' || args[0].Text[i-1] > '9' ||
			args[0].Text[i+1] < '0' || args[0].Text[i+1] > '9' {
			return bad("the line number must be a decimal digit sequence")
		}
	}
	n, err := strconv.ParseUint(digits.String(), 10, 31)
	if err != nil || n == 0 {
		return bad("the line number must be between 1 and 2147483647")
	}
	if len(args) == 2 {
		if args[1].Kind != ppString || !strings.HasPrefix(args[1].Text, "\"") {
			return bad("the file name must be a character string literal")
		}
		p.warnDelimitedLiteralEscape(args[1])
		_, units, err := decodeCStringLiterals(args[1:], p.target)
		if err != nil {
			return 0, currentName, err
		}
		var b strings.Builder
		for _, c := range units[:len(units)-1] {
			if c == 0 {
				return bad("the file name contains a null character")
			}
			b.WriteByte(byte(c))
		}
		currentName = b.String()
	}
	return int(n), currentName, nil
}

type conditionalGroup struct {
	parent    bool
	taken     bool
	otherwise bool
	pos       SourcePosition
}

func (p *preprocessor) conditionalDirective(tokens []PpToken, active bool, groups *[]conditionalGroup, from string) (bool, error) {
	macros := p.macros
	if len(tokens) == 0 {
		return active, nil
	}
	directive, arguments := tokens[0], tokens[1:]
	switch directive.Text {
	case "if", "ifdef", "ifndef":
		selected := false
		if active {
			var err error
			selected, err = p.condition(directive, arguments, from)
			if err != nil {
				return false, err
			}
		}
		*groups = append(*groups, conditionalGroup{parent: active, taken: selected, pos: directive.Pos})
		return active && selected, nil
	case "elif", "elifdef", "elifndef", "else", "endif":
		if len(*groups) == 0 {
			return false, directive.Pos.Errorf("#%s without matching #if", directive.Text)
		}
		group := &(*groups)[len(*groups)-1]
		if directive.Text == "endif" {
			if len(arguments) != 0 {
				return false, arguments[0].Pos.Errorf("unexpected token after #endif")
			}
			parent := group.parent
			*groups = (*groups)[:len(*groups)-1]
			return parent, nil
		}
		if group.otherwise {
			return false, directive.Pos.Errorf("#%s after #else", directive.Text)
		}
		if directive.Text == "else" {
			if len(arguments) != 0 {
				return false, arguments[0].Pos.Errorf("unexpected token after #else")
			}
			group.otherwise = true
			selected := group.parent && !group.taken
			group.taken = group.taken || selected
			return selected, nil
		}
		if !group.parent || group.taken {
			return false, nil
		}
		selected, err := p.condition(directive, arguments, from)
		if err != nil {
			return false, err
		}
		group.taken = selected
		return selected, nil
	default:
		if active {
			err := macros.directive(tokens, p.options.GNU, p.options.systemFile(p.current))
			if len(tokens) > 1 && (tokens[0].Text == "define" || tokens[0].Text == "undef") {
				p.memo.invalidate(tokens[1].Text)
			}
			return active, err
		}
		return active, nil
	}
}

func (p *preprocessor) condition(directive PpToken, tokens []PpToken, from string) (bool, error) {
	// An eligible #elif can be evaluated while the preceding group is inactive.
	if err := rejectVariadicIdentifiers(tokens); err != nil {
		return false, err
	}
	macros := p.macros
	switch directive.Text {
	case "ifdef", "ifndef", "elifdef", "elifndef":
		if len(tokens) != 1 || tokens[0].Kind != ppIdentifier {
			return false, directive.Pos.Errorf("#%s requires exactly one macro name", directive.Text)
		}
		_, defined := macros[tokens[0].Text]
		defined = defined || predefinedMacro(tokens[0].Text)
		if directive.Text == "ifndef" || directive.Text == "elifndef" {
			defined = !defined
		}
		return defined, nil
	}

	expanded, err := p.expandChunk(nil, protectDefinedOperators(tokens))
	if err != nil {
		return false, err
	}
	expanded, err = p.replaceResourceQueries(expanded, from)
	if err != nil {
		return false, err
	}
	expanded, err = replaceAttributeQueries(expanded, p.options.GNU)
	if err != nil {
		return false, err
	}
	expanded, err = macros.replaceDefinedOperators(expanded)
	if err != nil {
		return false, err
	}
	p.warnDelimitedLiteralEscapes(expanded)
	return evaluatePPCondition(expanded, p.target, directive.Pos)
}

// Keep defined and its operand intact during macro expansion. Resource
// queries may consume these tokens as parameters of their own.
func protectDefinedOperators(tokens []PpToken) []PpToken {
	tokens = append([]PpToken(nil), tokens...)
	for i := range tokens {
		if tokens[i].Kind != ppIdentifier || tokens[i].Text != "defined" {
			continue
		}
		tokens[i].Kind = ppDefined
		operand := i + 1
		if operand < len(tokens) && tokens[operand].Text == "(" {
			operand++
		}
		if operand < len(tokens) && tokens[operand].Kind == ppIdentifier {
			tokens[operand].Kind = ppDefinedOperand
		}
	}
	return tokens
}

func (macros macroTable) replaceDefinedOperators(tokens []PpToken) ([]PpToken, error) {
	replaced := tokens[:0]
	for i := 0; i < len(tokens); i++ {
		token := tokens[i]
		if token.Text != "defined" || token.Kind != ppDefined && token.Kind != ppIdentifier {
			replaced = append(replaced, token)
			continue
		}
		if token.Kind != ppDefined {
			return nil, token.Pos.Errorf("defined cannot be generated by macro expansion")
		}
		i++
		parenthesized := i < len(tokens) && tokens[i].Text == "("
		if parenthesized {
			i++
		}
		if i >= len(tokens) || tokens[i].Kind != ppDefinedOperand {
			return nil, token.Pos.Errorf("expected a macro name after defined")
		}
		_, defined := macros[tokens[i].Text]
		defined = defined || predefinedMacro(tokens[i].Text)
		if parenthesized {
			i++
			if i >= len(tokens) || tokens[i].Text != ")" {
				return nil, token.Pos.Errorf("expected ')' after defined operand")
			}
		}
		token.Kind = PpNumber
		token.Text = "0"
		token.synthesize(locBuiltin)
		if defined {
			token.Text = "1"
		}
		replaced = append(replaced, token)
	}
	return replaced, nil
}

func canonicalPunctuator(s string) string {
	switch s {
	case "<:":
		return "["
	case ":>":
		return "]"
	case "<%":
		return "{"
	case "%>":
		return "}"
	case "%:":
		return "#"
	case "%:%:":
		return "##"
	default:
		return s
	}
}

func (macros macroTable) directive(tokens []PpToken, gnu, system bool) error {
	if len(tokens) == 0 {
		return nil
	}
	directive, arguments := tokens[0], tokens[1:]
	switch directive.Text {
	case "pragma":
		return handlePragma(directive, arguments)
	case "define", "undef":
		if len(arguments) == 0 || arguments[0].Kind != ppIdentifier {
			return directive.Pos.Errorf("#%s requires a macro name", directive.Text)
		}
		name, rest := arguments[0], arguments[1:]
		if name.Text == "__VA_ARGS__" || name.Text == "__VA_OPT__" {
			return name.Pos.Errorf("%s may occur only in a variadic macro replacement list", name.Text)
		}
		if reservedPredefinedMacro(name.Text) {
			return name.Pos.Errorf("cannot #%s predefined macro %s", directive.Text, name.Text)
		}
		if directive.Text == "undef" {
			if len(rest) != 0 {
				return rest[0].Pos.Errorf("unexpected token after #undef")
			}
			delete(macros, name.Text)
			return nil
		}
		def, err := parseMacro(name, rest, gnu)
		if err != nil {
			return err
		}
		if previous, defined := macros[name.Text]; defined && !sameMacro(previous, def) && !system {
			return name.Pos.Errorf("incompatible redefinition of macro %q", name.Text)
		}
		def.pos = name.Pos
		macros[name.Text] = def
		return nil
	case "error":
		var message strings.Builder
		for _, token := range arguments {
			if token.Space && message.Len() != 0 {
				message.WriteByte(' ')
			}
			message.WriteString(token.Text)
		}
		return directive.Pos.Errorf("#error %s", message.String())
	default:
		return directive.Pos.Errorf("unsupported preprocessing directive #%s", directive.Text)
	}
}

func parseMacro(name PpToken, tokens []PpToken, gnu bool) (macroDefinition, error) {
	var def macroDefinition
	if len(tokens) > 0 && !tokens[0].Space {
		if tokens[0].Text != "(" {
			return def, tokens[0].Pos.Errorf("expected whitespace before object-like macro replacement")
		}
		def.function = true
		var err error
		parameterTokens := tokens[1:]
		var variadicName string
		def.params, def.variadic, tokens, variadicName, err = macroParameters(name, parameterTokens, gnu)
		if err != nil {
			return def, err
		}
		for i := range def.params {
			def.paramSpellings = append(def.paramSpellings, parameterTokens[2*i].SourceSpelling())
		}
		if variadicName != "" {
			// The named variadic parameter is __VA_ARGS__ in the replacement.
			renamed := make([]PpToken, len(tokens))
			copy(renamed, tokens)
			for i := range renamed {
				if renamed[i].Kind == ppIdentifier && renamed[i].Text == variadicName {
					renamed[i].Text = "__VA_ARGS__"
				}
			}
			tokens = renamed
		}
	}
	if err := validateMacroReplacement(def, tokens, false); err != nil {
		return def, err
	}
	def.replacement = tokens
	return def, nil
}

func vaOptEnd(tokens []PpToken, start int) (int, error) {
	if start+1 >= len(tokens) || tokens[start+1].Text != "(" {
		return 0, tokens[start].Pos.Errorf("expected '(' after __VA_OPT__")
	}
	depth := 0
	for i := start + 2; i < len(tokens); i++ {
		if tokens[i].Text == "__VA_OPT__" && tokens[i].Kind == ppIdentifier {
			return 0, tokens[i].Pos.Errorf("nested __VA_OPT__ is not permitted")
		}
		switch tokens[i].Text {
		case "(":
			depth++
		case ")":
			if depth == 0 {
				return i, nil
			}
			depth--
		}
	}
	return 0, tokens[start].Pos.Errorf("unterminated __VA_OPT__")
}

func validateMacroReplacement(def macroDefinition, tokens []PpToken, inside bool) error {
	for i := 0; i < len(tokens); i++ {
		token := tokens[i]
		if token.Kind == ppIdentifier && (token.Text == "__VA_ARGS__" || token.Text == "__VA_OPT__") && !def.variadic {
			return token.Pos.Errorf("%s requires a variadic macro", token.Text)
		}
		if token.Kind == ppIdentifier && token.Text == "__VA_OPT__" {
			if inside {
				return token.Pos.Errorf("nested __VA_OPT__ is not permitted")
			}
			end, err := vaOptEnd(tokens, i)
			if err != nil {
				return err
			}
			if err := validateMacroReplacement(def, tokens[i+2:end], true); err != nil {
				return err
			}
			i = end
			continue
		}
		if def.function && isMacroOperator(token, "#") && (i+1 == len(tokens) || (def.paramIndex(tokens[i+1]) < 0 && !(def.variadic && tokens[i+1].Text == "__VA_OPT__"))) {
			return token.Pos.Errorf("expected a macro parameter after '#'")
		}
		if isMacroOperator(token, "##") && (i == 0 || i == len(tokens)-1) {
			return token.Pos.Errorf("'##' cannot begin or end a macro replacement list")
		}
	}
	return nil
}

// macroParameters parses the parameter list after '('. It also accepts the
// GNU named variadic parameter (#define f(a, rest...)): the fourth result is
// its name, "" otherwise, and the list is otherwise treated as ending in "...".
func macroParameters(name PpToken, tokens []PpToken, gnu bool) ([]string, bool, []PpToken, string, error) {
	for i := 0; gnu && i+2 < len(tokens); i++ {
		if tokens[i].Kind == ppIdentifier && tokens[i+1].Text == "..." && tokens[i+2].Text == ")" && (i == 0 || tokens[i-1].Text == ",") {
			if tokens[i].Text == "__VA_ARGS__" || tokens[i].Text == "__VA_OPT__" {
				break
			}
			head := append(append([]PpToken(nil), tokens[:i]...), tokens[i+1:]...)
			params, variadic, rest, err := plainMacroParameters(name, head)
			return params, variadic, rest, tokens[i].Text, err
		}
	}
	params, variadic, rest, err := plainMacroParameters(name, tokens)
	return params, variadic, rest, "", err
}

func plainMacroParameters(name PpToken, tokens []PpToken) ([]string, bool, []PpToken, error) {
	if len(tokens) != 0 && tokens[0].Text == ")" {
		return nil, false, tokens[1:], nil
	}
	var params []string
	seen := make(map[string]bool)
	for i := 0; i < len(tokens); i += 2 {
		param := tokens[i]
		if param.Text == "..." {
			if i+1 >= len(tokens) || tokens[i+1].Text != ")" {
				return nil, false, nil, param.Pos.Errorf("expected ')' after '...'")
			}
			return params, true, tokens[i+2:], nil
		}
		if param.Kind != ppIdentifier || param.Text == "__VA_ARGS__" || param.Text == "__VA_OPT__" {
			return nil, false, nil, param.Pos.Errorf("expected a macro parameter")
		}
		if seen[param.Text] {
			return nil, false, nil, param.Pos.Errorf("duplicate macro parameter %q", param.Text)
		}
		params = append(params, param.Text)
		seen[param.Text] = true
		if i+1 == len(tokens) {
			break
		}
		switch tokens[i+1].Text {
		case ")":
			return params, false, tokens[i+2:], nil
		case ",":
		default:
			return nil, false, nil, tokens[i+1].Pos.Errorf("expected ',' or ')' in macro parameter list")
		}
	}
	return nil, false, nil, name.Pos.Errorf("unterminated macro parameter list")
}

func sameMacro(a, b macroDefinition) bool {
	if a.function != b.function || a.variadic != b.variadic || len(a.params) != len(b.params) || len(a.replacement) != len(b.replacement) {
		return false
	}
	for i := range a.params {
		if a.paramSpellings[i] != b.paramSpellings[i] {
			return false
		}
	}
	for i, x := range a.replacement {
		y := b.replacement[i]
		if x.Kind != y.Kind || x.SourceSpelling() != y.SourceSpelling() || i != 0 && x.Space != y.Space {
			return false
		}
	}
	return true
}

func (p *preprocessor) expandChunk(output, tokens []PpToken) ([]PpToken, error) {
	if !p.chunkNeedsExpansion(tokens) {
		return append(output, tokens...), nil
	}
	input := make([]expansionToken, len(tokens))
	for i, token := range tokens {
		input[i].PpToken = token
	}
	result, _, err := p.macros.expandTokensMemo(input, p.memo)
	if err != nil {
		return nil, err
	}
	output = slices.Grow(output, len(result))
	pragma := false
	for i := range result {
		if result[i].Kind == ppIdentifier && result[i].Text == "_Pragma" {
			pragma = true
			break
		}
	}
	if !pragma {
		// Nothing reads ahead: copy without the reversed stack.
		for i := range result {
			output = append(output, result[i].PpToken)
		}
		return output, nil
	}
	pending := pushExpansion(make([]expansionToken, 0, len(result)), result)
	for len(pending) > 0 {
		token := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if token.Kind == ppIdentifier && token.Text == "_Pragma" {
			var marker *PpToken
			pending, marker, err = p.consumePragma(token, pending)
			if err != nil {
				return nil, err
			}
			if marker != nil {
				output = append(output, *marker)
			}
		} else {
			output = append(output, token.PpToken)
		}
	}
	return output, nil
}

// chunkNeedsExpansion reports whether macro expansion can change tokens. It
// cannot when no identifier is a macro, an operator or a built-in that
// expandTokensIn replaces. Skipping the pass saves several copies of the
// token stream for text such as large initializers.
func (p *preprocessor) chunkNeedsExpansion(tokens []PpToken) bool {
	for i := range tokens {
		t := &tokens[i]
		if t.Kind != ppIdentifier {
			continue
		}
		switch t.Text {
		case "_Pragma", "__has_include", "__has_embed", "__LINE__", "__FILE__",
			"__STDC_EMBED_NOT_FOUND__", "__STDC_EMBED_FOUND__", "__STDC__", "__STDC_UTF_16__",
			"__STDC_UTF_32__", "__STDC_IEC_559__", "__STDC_IEC_60559_BFP__",
			"__STDC_EMBED_EMPTY__", "__STDC_VERSION__":
			return true
		}
		if _, defined := p.macros[t.Text]; defined {
			return true
		}
	}
	return false
}

// maxExpansionGrowth bounds how many more tokens than its input one source
// chunk or macro argument may expand to. Nested macros that double their
// replacement otherwise produce an exponential number of tokens from a few
// lines of source, at up to 30 microseconds each.
const maxExpansionGrowth = 1 << 16

// expansionWork meters the tokens that macro substitution copies. Reading the
// arguments of nested invocations in place makes ID(ID(...)) linear, but a
// replacement such as (x) copies the expanded argument at every level, so n
// nested invocations copy O(n^2) tokens.
type expansionWork struct {
	copied, limit int
	memo          *macroMemo // Object-like template cache; nil when off.
	// The fields below are only used while memo builds a template from a probe
	// expansion (macro_memo.go).
	track  bool                // Record peak and unsafe.
	depth  int                 // Nesting of expandTokensIn calls while track is set.
	peak   int                 // Largest len(output)+len(stack) of the outermost call.
	unsafe bool                // The expansion depended on position or on the following tokens.
	deps   map[string]struct{} // Every identifier looked up in the macro table.
}

const (
	maxExpansionWork    = 1 << 22
	expansionWorkPerTok = 8
)

func (macros macroTable) expandTokens(input []expansionToken) ([]expansionToken, bool, error) {
	return macros.expandTokensMemo(input, nil)
}

func (macros macroTable) expandTokensMemo(input []expansionToken, memo *macroMemo) ([]expansionToken, bool, error) {
	work := &expansionWork{limit: maxExpansionWork + expansionWorkPerTok*len(input), memo: memo}
	return macros.expandTokensIn(input, nil, 0, work)
}

func (macros macroTable) expandViewIn(input []expansionToken, views argumentViews, param int, work *expansionWork) ([]expansionToken, bool, error) {
	table, offset := views.of(param)
	return macros.expandTokensIn(input, table, offset, work)
}

// expandTokensIn expands input, which is table.tokens[offset:] for the
// parenthesis table when one is supplied.
func (macros macroTable) expandTokensIn(input []expansionToken, table *parenTable, offset int, work *expansionWork) ([]expansionToken, bool, error) {
	if work.track {
		work.depth++
		output, endSpace, err := macros.expandLoop(input, table, offset, work)
		work.depth--
		return output, endSpace, err
	}
	return macros.expandLoop(input, table, offset, work)
}

// initialTokenCap bounds the capacity reserved up front for a token slice
// whose final length is usually far below the input's: an invocation nested n
// deep sees an input of O(n) tokens at every level, so reserving all of it
// costs O(n^2) memory (80 GB virtual for 16,000 nested invocations) for an
// output of one token. append grows what is really needed.
func initialTokenCap(n int) int { return min(n, 64) }

func (macros macroTable) expandLoop(input []expansionToken, table *parenTable, offset int, work *expansionWork) ([]expansionToken, bool, error) {
	outermost := work.track && work.depth == 1
	// The next token is at the end of pending. Prepending a replacement to
	// the unconsumed stream then takes time proportional to the replacement.
	// The unconsumed input is read in place, so entering an argument costs
	// nothing however deeply invocations nest.
	stream := tokenStream{rest: input, table: table, restOffset: offset}
	output := make([]expansionToken, 0, initialTokenCap(len(input)))
	endSpace := false
	for stream.len() > 0 {
		token := stream.next()
		if outermost && len(output)+len(stream.stack) > work.peak {
			work.peak = len(output) + len(stream.stack)
		}
		if len(output)+len(stream.stack) > len(input)+maxExpansionGrowth {
			return nil, false, token.Pos.Errorf("macro expansion is too large (grew by more than %d tokens)", maxExpansionGrowth)
		}
		// A directly written angle header in a resource query is a header
		// name, not a sequence whose identifiers are macro-expanded. Do this
		// during rescan too, so aliases for the query operator work.
		if token.Kind == ppIdentifier && (token.Text == "__has_include" || token.Text == "__has_embed") {
			work.unsafe = true // Reads the tokens that follow.
		}
		if token.Kind == ppIdentifier && (token.Text == "__has_include" || token.Text == "__has_embed") && stream.len() >= 3 && stream.at(0).Text == "(" && stream.at(1).Text == "<" {
			stream.flatten()
			pending := stream.stack
			var spelling strings.Builder
			spelling.WriteByte('<')
			for i := len(pending) - 3; i >= 0; i-- {
				part := pending[i]
				if part.Text == ">" {
					spelling.WriteByte('>')
					header := pending[len(pending)-2]
					header.Kind, header.Text = ppHeader, spelling.String()
					header.synthesize(0)
					open := pending[len(pending)-1]
					pending = append(pending[:i], header, open)
					stream.stack = pending
					break
				}
				if part.Kind == PpNewline {
					break
				}
				if part.Space {
					spelling.WriteByte(' ')
				}
				spelling.WriteString(part.SourceSpelling())
			}
		}
		if token.Kind == ppIdentifier {
			if token.Text == "_Pragma" {
				work.unsafe = true
				// Process the operator only after its entire operand has been
				// macro-expanded, including during argument prescan.
				output = append(output, token)
				continue
			}
			value := ""
			switch token.Text {
			case "__STDC_EMBED_NOT_FOUND__":
				value = "0"
			case "__STDC_EMBED_FOUND__", "__STDC__", "__STDC_UTF_16__", "__STDC_UTF_32__", "__STDC_IEC_559__":
				value = "1"
			case "__STDC_IEC_60559_BFP__":
				value = "202311L"
			case "__STDC_EMBED_EMPTY__":
				value = "2"
			case "__STDC_VERSION__":
				value = "202311L"
			}
			if value != "" {
				token.Kind, token.Text = PpNumber, value
				token.synthesize(locBuiltin)
				output = append(output, token)
				continue
			}
		}
		if token.Kind == ppIdentifier && predefinedLocation(token.Text) {
			work.unsafe = true
			token.synthesize(locBuiltin)
			if token.Text == "__LINE__" {
				token.Kind, token.Text = PpNumber, strconv.Itoa(token.Pos.Line)
			} else {
				token.Kind, token.Text = ppString, strconv.QuoteToASCII(token.Pos.Name)
			}
			output = append(output, token)
			continue
		}
		if work.deps != nil && token.Kind == ppIdentifier {
			work.deps[token.Text] = struct{}{}
		}
		def, defined := macros[token.Text]
		if token.Kind != ppIdentifier || !defined || token.hidden.has(token.Text) {
			output = append(output, token)
			continue
		}
		if !def.function && work.memo != nil {
			if tpl := work.memo.lookup(macros, def, token); tpl != nil &&
				len(output)+len(stream.stack)+tpl.peak+1 <= len(input)+maxExpansionGrowth &&
				work.copied+tpl.copied <= work.limit {
				work.copied += tpl.copied
				output = tpl.replay(output, token)
				if tpl.endSpace || len(tpl.tokens) == 0 && token.Space {
					if stream.len() != 0 {
						stream.markSpace()
					} else {
						endSpace = true
					}
				}
				continue
			}
		}
		var arguments [][]expansionToken
		var views argumentViews
		var close expansionToken
		if def.function {
			next := 0
			for next < stream.len() && stream.at(next).Kind == PpNewline {
				next++
			}
			if next >= stream.len() || stream.at(next).Text != "(" {
				output = append(output, token)
				continue
			}
			var err error
			if stream.table == nil && len(stream.rest) != 0 {
				stream.table, stream.restOffset = newParenTable(stream.rest), 0
			}
			arguments, views, next, err = macroArguments(&stream, next, token, len(def.params), def.variadic)
			if err != nil {
				return nil, false, err
			}
			close = stream.at(next)
			stream.consume(next + 1)
		}
		replacement, trailingSpace, err := macros.substitute(def, token, close, arguments, views, work)
		if err != nil {
			return nil, false, err
		}
		// Removing an empty macro must not remove the whitespace that
		// preceded its invocation: a later stringification can observe it.
		space := len(replacement) == 0 && token.Space || len(replacement) != 0 && trailingSpace
		if space {
			if stream.len() != 0 {
				stream.markSpace()
			} else {
				endSpace = true
			}
		}
		stream.stack = pushExpansion(stream.stack, replacement)
	}
	return output, endSpace, nil
}

func pushExpansion(stack, tokens []expansionToken) []expansionToken {
	for i := len(tokens) - 1; i >= 0; i-- {
		stack = append(stack, tokens[i])
	}
	return stack
}

// tokenStream is the unconsumed token sequence of a rescan: a stack of
// tokens produced by replacements (next token last) in front of the
// original input, which is only ever read.
type tokenStream struct {
	stack      []expansionToken
	rest       []expansionToken
	table      *parenTable // Describes rest: rest[0] is table.tokens[restOffset].
	restOffset int
}

// parenTable indexes a token sequence so that the end of a parenthesised
// group is found without scanning it: nested invocations then cost time
// proportional to what is outside their arguments.
type parenTable struct {
	closer   []int32 // For "(" at i, the index of its ")"; -1 when unmatched.
	newlines []int32 // Number of newline tokens before index i.
}

func newParenTable(tokens []expansionToken) *parenTable {
	table := &parenTable{closer: make([]int32, len(tokens)), newlines: make([]int32, len(tokens)+1)}
	var open []int32
	for i, token := range tokens {
		table.newlines[i+1] = table.newlines[i]
		switch {
		case token.Kind == PpNewline:
			table.newlines[i+1]++
		case token.Text == "(":
			table.closer[i] = -1
			open = append(open, int32(i))
		case token.Text == ")":
			if n := len(open); n != 0 {
				table.closer[open[n-1]] = int32(i)
				open = open[:n-1]
			}
		}
	}
	return table
}

// argumentViews says which arguments are views of the table's tokens.
type argumentViews struct {
	table   *parenTable
	offsets []int // Index in table of each argument's first token; -1 for a copy.
}

func (v argumentViews) of(param int) (*parenTable, int) {
	if v.table == nil || param >= len(v.offsets) || v.offsets[param] < 0 {
		return nil, 0
	}
	return v.table, v.offsets[param]
}

func (s *tokenStream) len() int { return len(s.stack) + len(s.rest) }

// at returns the i'th unconsumed token.
func (s *tokenStream) at(i int) expansionToken {
	if i < len(s.stack) {
		return s.stack[len(s.stack)-1-i]
	}
	return s.rest[i-len(s.stack)]
}

func (s *tokenStream) next() expansionToken {
	if n := len(s.stack); n != 0 {
		token := s.stack[n-1]
		s.stack = s.stack[:n-1]
		return token
	}
	token := s.rest[0]
	s.rest = s.rest[1:]
	s.restOffset++
	return token
}

func (s *tokenStream) consume(n int) {
	if n <= len(s.stack) {
		s.stack = s.stack[:len(s.stack)-n]
		return
	}
	n -= len(s.stack)
	s.stack = s.stack[:0]
	s.rest = s.rest[n:]
	s.restOffset += n
}

// markSpace records whitespace before the next token without modifying the
// shared input.
func (s *tokenStream) markSpace() {
	if len(s.stack) == 0 {
		s.stack = append(s.stack, s.rest[0])
		s.rest = s.rest[1:]
		s.restOffset++
	}
	s.stack[len(s.stack)-1].Space = true
}

// flatten moves the input onto the stack so it can be edited in place.
func (s *tokenStream) flatten() {
	stack := make([]expansionToken, 0, len(s.rest)+len(s.stack))
	stack = pushExpansion(stack, s.rest)
	s.stack = append(stack, s.stack...)
	s.rest, s.table = nil, nil
}

func macroArguments(s *tokenStream, open int, name expansionToken, arity int, variadic bool) ([][]expansionToken, argumentViews, int, error) {
	// Find each argument as a range of logical positions, then materialise
	// it: as a view of the input when it has no newline to drop, else a copy.
	type span struct{ from, to int }
	spans := []span{{open + 1, open + 1}}
	depth := 0
	total := s.len()
	stack := len(s.stack)
	unterminated := func() ([][]expansionToken, argumentViews, int, error) {
		return nil, argumentViews{}, 0, name.Pos.Errorf("unterminated invocation of macro %q", name.Text)
	}
	for i := open + 1; i < total; {
		token := s.at(i)
		switch token.Text {
		case "\n":
			if token.Kind == PpNewline {
				spans[len(spans)-1].to = i + 1
				i++
				continue
			}
		case ",":
			if depth == 0 && (!variadic || len(spans) <= arity) {
				spans[len(spans)-1].to = i
				spans = append(spans, span{i + 1, i + 1})
				i++
				continue
			}
		case "(":
			if i >= stack && s.table != nil {
				// Jump over the whole balanced group.
				at := s.restOffset + i - stack
				closer := int(s.table.closer[at])
				if closer < 0 {
					return unterminated()
				}
				i += closer - at
				break
			}
			depth++
		case ")":
			if depth == 0 {
				args := make([][]expansionToken, len(spans))
				views := argumentViews{offsets: make([]int, len(spans))}
				if s.table != nil {
					views.table = s.table
				}
				for k := range spans {
					var view bool
					args[k], view = s.argument(spans[k].from, spans[k].to)
					views.offsets[k] = -1
					if view {
						views.offsets[k] = s.restOffset + spans[k].from - stack
					}
				}
				if !variadic && arity == 0 && len(args) == 1 && len(args[0]) == 0 {
					args = nil
				}
				if variadic && len(args) == arity {
					args = append(args, nil)
				}
				if (!variadic && len(args) != arity) || (variadic && len(args) != arity+1) {
					return nil, argumentViews{}, 0, name.Pos.Errorf("macro %q expects %d arguments, got %d", name.Text, arity, len(args))
				}
				return args, views, i, nil
			}
			depth--
		}
		spans[len(spans)-1].to = i + 1
		i++
	}
	return unterminated()
}

// argument returns the tokens at logical positions [from, to) without
// newlines; a newline makes the following token carry its whitespace. It
// reports whether the result is a view of the stream's table.
func (s *tokenStream) argument(from, to int) ([]expansionToken, bool) {
	if from >= len(s.stack) && s.table != nil {
		lo, hi := from-len(s.stack), to-len(s.stack)
		if s.table.newlines[s.restOffset+hi] == s.table.newlines[s.restOffset+lo] {
			return s.rest[lo:hi:hi], true
		}
	}
	var result []expansionToken
	space := false
	for i := from; i < to; i++ {
		token := s.at(i)
		if token.Kind == PpNewline {
			space = true
			continue
		}
		token.Space = token.Space || space
		space = false
		result = append(result, token)
	}
	return result, false
}

type substitutionToken struct {
	expansionToken
	paste       bool
	placemarker bool
	spaceOnly   bool // Whitespace from an empty ordinary substitution, not a paste operand.
}

func isMacroOperator(token PpToken, operator string) bool {
	return token.Kind == ppPunctuator && canonicalPunctuator(token.Text) == operator
}

func (macros macroTable) substitute(def macroDefinition, name, close expansionToken, args [][]expansionToken, views argumentViews, work *expansionWork) ([]expansionToken, bool, error) {
	base := name.hidden
	if def.function {
		base = base.intersect(close.hidden)
	}
	hidden := base.add(name.Text)
	rec := &Expansion{macro: name.Text, call: name.loc, parent: name.Exp}
	parts, err := macros.substituteParts(def, def.replacement, name, args, views, hidden, rec, work)
	if err != nil {
		return nil, false, err
	}
	replacement, trailingSpace, err := pasteReplacement(parts)
	if err != nil {
		return nil, false, err
	}
	if work.copied += len(replacement); work.copied > work.limit {
		return nil, false, name.Pos.Errorf("macro expansion is too large (more than %d tokens copied)", work.limit)
	}
	if len(replacement) > 0 {
		replacement[0].Space = name.Space
	}
	return replacement, trailingSpace, nil
}

// substituteParts leaves placemarkers intact so a va-opt-replacement can act
// as a single argument to surrounding # and ## operators.
func (macros macroTable) substituteParts(def macroDefinition, tokens []PpToken, name expansionToken, args [][]expansionToken, views argumentViews, hidden hideSet, rec *Expansion, work *expansionWork) ([]substitutionToken, error) {
	prescan := make([][]expansionToken, len(args))
	scanned := make([]bool, len(args))
	prescanSpace := make([]bool, len(args))
	size := len(tokens)
	for _, argument := range args {
		size += len(argument)
	}
	parts := make([]substitutionToken, 0, initialTokenCap(size))
	for i := 0; i < len(tokens); i++ {
		token := tokens[i]
		token.Pos = name.Pos
		token.Exp = rec
		stringify := def.function && isMacroOperator(token, "#")
		if stringify {
			i++
			token.Kind = ppString
			token.synthesize(locStringified)
			if tokens[i].Text != "__VA_OPT__" {
				token.Text = stringifyMacroArgument(args[def.paramIndex(tokens[i])])
				parts = append(parts, substitutionToken{expansionToken: expansionToken{token, hidden}})
				continue
			}
		}
		if tokens[i].Kind == ppIdentifier && tokens[i].Text == "__VA_OPT__" && def.variadic {
			end, err := vaOptEnd(tokens, i)
			if err != nil {
				return nil, err
			}
			expanded, _, err := macros.expandViewIn(args[len(def.params)], views, len(def.params), work)
			if err != nil {
				return nil, err
			}
			var inner []substitutionToken
			if len(expanded) > 0 {
				inner, err = macros.substituteParts(def, tokens[i+2:end], name, args, views, hidden, rec, work)
				if err != nil {
					return nil, err
				}
				inner, err = pasteParts(inner)
				if err != nil {
					return nil, err
				}
			}
			hasToken := false
			for _, part := range inner {
				if !part.spaceOnly {
					hasToken = true
					break
				}
			}
			if !hasToken {
				inner = []substitutionToken{{placemarker: true}}
			}
			if stringify {
				argument, _ := flattenSubstitutionParts(inner)
				token.Text = stringifyMacroArgument(argument)
				parts = append(parts, substitutionToken{expansionToken: expansionToken{token, hidden}})
			} else {
				inner[0].Space = token.Space
				parts = append(parts, inner...)
			}
			i = end
			continue
		}
		if isMacroOperator(token, "##") {
			parts = append(parts, substitutionToken{expansionToken: expansionToken{token, hidden}, paste: true})
			continue
		}
		param := def.paramIndex(token)
		if param < 0 {
			parts = append(parts, substitutionToken{expansionToken: expansionToken{token, hidden}})
			continue
		}
		raw := i > 0 && isMacroOperator(tokens[i-1], "##") || i+1 < len(tokens) && isMacroOperator(tokens[i+1], "##")
		argument := args[param]
		if !raw {
			if !scanned[param] {
				expanded, trailingSpace, err := macros.expandViewIn(argument, views, param, work)
				if err != nil {
					return nil, err
				}
				prescan[param], scanned[param] = expanded, true
				prescanSpace[param] = trailingSpace
			}
			argument = prescan[param]
		}
		if len(argument) == 0 {
			parts = append(parts, substitutionToken{expansionToken: expansionToken{PpToken: token}, placemarker: raw, spaceOnly: !raw})
			continue
		}
		var lastIn, lastOut hideSet
		for j, arg := range argument {
			if j == 0 {
				arg.Space = token.Space
			}
			if arg.hidden != lastIn || lastOut == nil {
				lastIn = arg.hidden
				lastOut = mergeHidden(arg.hidden, hidden)
			}
			arg.hidden = lastOut
			arg.Exp = rec
			parts = append(parts, substitutionToken{expansionToken: arg})
		}
		if !raw && prescanSpace[param] {
			parts = append(parts, substitutionToken{expansionToken: expansionToken{PpToken: PpToken{Space: true}}, spaceOnly: true})
		}
	}
	return parts, nil
}

// The standard leaves the order of multiple ## operators unspecified.
// Process them from left to right, then remove placemarkers before rescan.
func pasteReplacement(parts []substitutionToken) ([]expansionToken, bool, error) {
	joined, err := pasteParts(parts)
	if err != nil {
		return nil, false, err
	}
	result, trailingSpace := flattenSubstitutionParts(joined)
	return result, trailingSpace, nil
}

// Remove placemarkers while preserving whitespace at their positions for
// subsequent stringification or for the next token outside the replacement.
func flattenSubstitutionParts(joined []substitutionToken) ([]expansionToken, bool) {
	result := make([]expansionToken, 0, len(joined))
	space := false
	for _, token := range joined {
		if token.placemarker || token.spaceOnly {
			space = space || token.Space
		} else {
			token.Space = token.Space || space
			result = append(result, token.expansionToken)
			space = false
		}
	}
	return result, space
}

func pasteParts(parts []substitutionToken) ([]substitutionToken, error) {
	pastes := false
	for i := range parts {
		if parts[i].paste {
			pastes = true
			break
		}
	}
	if !pastes {
		return parts, nil
	}
	joined := make([]substitutionToken, 0, len(parts))
	for i := 0; i < len(parts); i++ {
		token := parts[i]
		if !token.paste {
			joined = append(joined, token)
			continue
		}
		// Whitespace left by an ordinary empty substitution is not a
		// preprocessing token and cannot be an operand of ##.
		for len(joined) != 0 && joined[len(joined)-1].spaceOnly {
			joined = joined[:len(joined)-1]
		}
		for i+1 < len(parts) && parts[i+1].spaceOnly {
			i++
		}
		if len(joined) == 0 || i+1 == len(parts) || parts[i+1].paste {
			return nil, token.Pos.Errorf("expected operands for '##'")
		}
		i++
		pasted, err := pasteTokens(joined[len(joined)-1], parts[i], token.Pos)
		if err != nil {
			return nil, err
		}
		joined[len(joined)-1] = pasted
	}
	return joined, nil
}

func pasteTokens(left, right substitutionToken, pos SourcePosition) (substitutionToken, error) {
	switch {
	case left.placemarker:
		right.Space = left.Space
		return right, nil
	case right.placemarker:
		return left, nil
	}
	spelling := left.SourceSpelling() + right.SourceSpelling()
	tokens, err := LexSource(spelling + "\n")
	if err != nil || len(tokens) != 3 || tokens[0].SourceSpelling() != spelling {
		return substitutionToken{}, pos.Errorf("'##' produced an invalid preprocessing token %q", spelling)
	}
	hidden := left.hidden.intersect(right.hidden)
	token := tokens[0]
	token.loc, token.Exp = left.loc, left.Exp
	token.flags = left.flags | locSynthesized | locPasted
	token.Pos = left.Pos
	token.Space = left.Space
	return substitutionToken{expansionToken: expansionToken{token, hidden}}, nil
}

func (def macroDefinition) paramIndex(token PpToken) int {
	if token.Kind == ppIdentifier {
		if def.variadic && token.Text == "__VA_ARGS__" {
			return len(def.params)
		}
		for i, name := range def.params {
			if name == token.Text {
				return i
			}
		}
	}
	return -1
}

func mergeHidden(a, b hideSet) hideSet { return a.union(b) }

// limitPos is the position to blame for a limit: the first token of the chunk.
func (p *preprocessor) limitPos(tokens []PpToken) SourcePosition {
	if len(tokens) > 0 {
		return tokens[0].Pos
	}
	return SourcePosition{Name: p.current}
}
