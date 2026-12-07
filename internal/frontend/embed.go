package frontend

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strconv"
	"strings"
)

// maxEmbedBytes bounds the number of generated tokens for a single directive.
const maxEmbedBytes = 16 << 20

type embedOptions struct {
	name                  string
	quoted                bool
	limit                 uint64
	limited               bool
	prefix, suffix, empty []PpToken
	unsupported           bool
	parametersExpanded    bool
}

// resourceName consumes just the resource name, leaving parameter tokens.
func (p *preprocessor) resourceName(tokens []PpToken) (string, bool, int, error) {
	if len(tokens) == 0 {
		return "", false, 0, fmt.Errorf("expected resource name")
	}
	if tokens[0].Kind == ppString || tokens[0].Kind == ppHeader {
		name, quoted, err := headerSpelling(tokens[0].Text)
		return name, quoted, 1, err
	}
	if tokens[0].Text == "<" {
		for i := 1; i < len(tokens); i++ {
			if tokens[i].Text == ">" {
				var name strings.Builder
				for _, token := range tokens[1:i] {
					if token.Space {
						name.WriteByte(' ')
					}
					name.WriteString(token.SourceSpelling())
				}
				return name.String(), false, i + 1, nil
			}
		}
	}
	return "", false, 0, fmt.Errorf("expected resource name")
}

func (p *preprocessor) parseEmbed(tokens []PpToken, expand bool, from string) (embedOptions, error) {
	var o embedOptions
	// Query operands have already been expanded as part of the surrounding
	// conditional expression. A macro-generated resource name also requires
	// expanding the entire directive before parsing its parameters.
	o.parametersExpanded = !expand
	name, quoted, n, err := p.resourceName(tokens)
	if err != nil && expand {
		tokens, err = p.expandChunk(nil, tokens)
		o.parametersExpanded = true
		if err == nil {
			name, quoted, n, err = p.resourceName(tokens)
		}
	}
	if err != nil {
		return o, err
	}
	o.name, o.quoted = name, quoted
	seen := make(map[string]bool)
	for i := n; i < len(tokens); {
		tok := tokens[i]
		if tok.Kind != ppIdentifier {
			return o, tok.Pos.Errorf("expected embed parameter")
		}
		key := tok.Text
		i++
		prefixed := i < len(tokens) && tokens[i].Text == "::"
		if prefixed {
			i++
			if i == len(tokens) || tokens[i].Kind != ppIdentifier {
				return o, tok.Pos.Errorf("expected prefixed parameter name")
			}
			key += "::" + tokens[i].Text
			i++
		} else if strings.HasPrefix(key, "__") && strings.HasSuffix(key, "__") && len(key) > 4 {
			key = key[2 : len(key)-2]
		}
		known := !prefixed && (key == "limit" || key == "prefix" || key == "suffix" || key == "if_empty")
		// In a __has_embed query an unsupported parameter makes the query
		// evaluate to __STDC_EMBED_NOT_FOUND__ instead of being an error
		// (6.10.2p7).
		if !known && !prefixed && expand {
			return o, tok.Pos.Errorf("unknown embed parameter %q", key)
		}
		if known && seen[key] {
			return o, tok.Pos.Errorf("duplicate embed parameter %q", key)
		}
		seen[key] = true
		if i >= len(tokens) || tokens[i].Text != "(" {
			if known {
				return o, tok.Pos.Errorf("embed parameter %q requires parentheses", key)
			}
			o.unsupported = true
			continue
		}
		start := i + 1
		stack := []string{")"}
		i++
		for i < len(tokens) && len(stack) > 0 {
			switch canonicalPunctuator(tokens[i].Text) {
			case "(":
				stack = append(stack, ")")
			case "[":
				stack = append(stack, "]")
			case "{":
				stack = append(stack, "}")
			case ")", "]", "}":
				if canonicalPunctuator(tokens[i].Text) != stack[len(stack)-1] {
					return o, tokens[i].Pos.Errorf("unbalanced embed parameter %q", key)
				}
				stack = stack[:len(stack)-1]
			}
			i++
		}
		if len(stack) != 0 {
			return o, tok.Pos.Errorf("unterminated embed parameter %q", key)
		}
		arg := tokens[start : i-1]
		switch key {
		case "limit":
			for _, t := range arg {
				if t.Text == "defined" {
					return o, t.Pos.Errorf("defined is not allowed in embed limit")
				}
			}
			expanded := arg
			if !o.parametersExpanded {
				expanded, err = p.expandChunk(nil, arg)
				if err != nil {
					return o, err
				}
			}
			for _, t := range expanded {
				if t.Text == "defined" {
					return o, t.Pos.Errorf("defined is not allowed in embed limit")
				}
			}
			expanded, err = p.replaceResourceQueries(expanded, from)
			if err != nil {
				return o, err
			}
			expanded, err = replaceAttributeQueries(expanded, p.options.GNU)
			if err != nil {
				return o, err
			}
			p.warnDelimitedLiteralEscapes(expanded)
			parser := ppExprParser{tokens: expanded, target: p.target}
			value, err := parser.conditional(true)
			if err != nil {
				return o, err
			}
			if parser.i != len(expanded) {
				return o, parser.err("unexpected token in embed limit")
			}
			if !value.unsigned && int64(value.bits) < 0 {
				return o, tok.Pos.Errorf("embed limit must not be negative")
			}
			o.limited, o.limit = true, value.bits
		case "prefix":
			o.prefix = arg
		case "suffix":
			o.suffix = arg
		case "if_empty":
			o.empty = arg
		default:
			o.unsupported = true
		}
	}
	return o, nil
}

// openResource follows the same virtual paths as #include; missing files are
// represented by a nil file. Other filesystem errors remain diagnostics.
func (p *preprocessor) openResource(name string, quoted bool, from string) (fs.File, error) {
	original := name
	name, ok := cleanIncludeName(name)
	if !ok {
		return nil, fmt.Errorf("invalid resource path %q", original)
	}
	var dirs []string
	roots := map[string]string{}
	if quoted {
		if from != "" && !validIncludePath(from) {
			return nil, fmt.Errorf("invalid source path %q", from)
		}
		dirs = append(dirs, path.Dir(from))
		roots[path.Dir(from)] = p.options.includeRoot(from)
	}
	dirs = append(dirs, p.options.IncludePaths...)
	dirs = append(dirs, ".")
	escaped := ""
	for _, dir := range dirs {
		if !validIncludePath(dir) {
			return nil, fmt.Errorf("invalid include search path %q", dir)
		}
		if p.options.IncludeFS == nil {
			continue
		}
		root := dir
		if r, ok := roots[dir]; ok {
			root = r
		}
		candidate, inside := includeCandidate(dir, root, name)
		if !inside {
			if escaped == "" {
				escaped = fmt.Sprintf("%q leaves the include root %q (from %q)", original, root, dir)
			}
			continue
		}
		if info, err := fs.Stat(p.options.IncludeFS, candidate); err == nil && !info.Mode().IsRegular() && !info.IsDir() {
			// Opening a FIFO blocks forever; a device may never end.
			return nil, fmt.Errorf("%s is not a regular file", candidate)
		}
		f, err := p.options.IncludeFS.Open(candidate)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		info, err := f.Stat()
		if err != nil {
			f.Close()
			return nil, err
		}
		if info.IsDir() {
			f.Close()
			continue
		}
		return f, nil
	}
	if escaped != "" {
		return nil, fmt.Errorf("resource path %s", escaped)
	}
	return nil, nil
}

func (p *preprocessor) embed(directive PpToken, operands []PpToken, from string) ([]PpToken, error) {
	o, err := p.parseEmbed(operands, true, from)
	if err != nil {
		return nil, directive.Pos.Errorf("invalid #embed: %v", err)
	}
	if o.unsupported {
		return nil, directive.Pos.Errorf("unsupported #embed parameter")
	}
	f, err := p.openResource(o.name, o.quoted, from)
	if err != nil {
		return nil, directive.Pos.Errorf("cannot embed %q: %v", o.name, err)
	}
	if f == nil {
		return nil, directive.Pos.Errorf("embed resource %q not found", o.name)
	}
	defer f.Close()
	max := uint64(maxEmbedBytes) + 1
	if o.limited && o.limit < max {
		max = o.limit
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(max)))
	if err != nil {
		return nil, directive.Pos.Errorf("cannot read embed resource %q: %v", o.name, err)
	}
	if len(data) > maxEmbedBytes {
		return nil, directive.Pos.Errorf("embed resource exceeds %d bytes", maxEmbedBytes)
	}
	var result []PpToken
	if len(data) == 0 {
		result = append(result, o.empty...)
	} else {
		result = append(result, o.prefix...)
		for i, b := range data {
			if i > 0 {
				result = append(result, PpToken{Kind: ppPunctuator, Text: ",", Pos: directive.Pos, loc: directive.loc, flags: locSynthesized | locBuiltin})
			}
			result = append(result, PpToken{Kind: PpNumber, Text: strconv.Itoa(int(b)), Pos: directive.Pos, loc: directive.loc, flags: locSynthesized | locBuiltin})
		}
		result = append(result, o.suffix...)
	}
	// If the resource name came from a macro, the whole directive,
	// including the inserted parameter tokens, was already expanded.
	if o.parametersExpanded {
		return result, nil
	}
	return p.expandChunk(nil, result)
}

// replaceResourceQueries handles the operators after the surrounding #if
// expression has been macro-expanded.
func (p *preprocessor) replaceResourceQueries(tokens []PpToken, from string) ([]PpToken, error) {
	var result []PpToken
	for i := 0; i < len(tokens); i++ {
		t := tokens[i]
		if t.Kind != ppIdentifier || (t.Text != "__has_embed" && t.Text != "__has_include") {
			result = append(result, t)
			continue
		}
		if i+1 >= len(tokens) || tokens[i+1].Text != "(" {
			return nil, t.Pos.Errorf("expected '(' after %s", t.Text)
		}
		start := i + 2
		depth := 1
		i = start
		// A macro may expand to the tokens of an angle-bracket resource
		// name. Parentheses inside that name are filename characters, not
		// delimiters in the surrounding query.
		if i < len(tokens) && tokens[i].Text == "<" {
			for i < len(tokens) && tokens[i].Text != ">" {
				i++
			}
			if i < len(tokens) {
				i++
			}
		}
		for i < len(tokens) && depth > 0 {
			switch tokens[i].Text {
			case "(":
				depth++
			case ")":
				depth--
			}
			i++
		}
		if depth != 0 {
			return nil, t.Pos.Errorf("unterminated %s", t.Text)
		}
		args := tokens[start : i-1]
		i--
		o, err := p.parseEmbed(args, false, from)
		if err != nil {
			return nil, t.Pos.Errorf("invalid %s: %v", t.Text, err)
		}
		if t.Text == "__has_include" {
			_, _, n, _ := p.resourceName(args)
			if n != len(args) {
				return nil, t.Pos.Errorf("unexpected tokens in __has_include")
			}
		}
		value := 0
		if !o.unsupported {
			f, err := p.openResource(o.name, o.quoted, from)
			if err != nil {
				return nil, t.Pos.Errorf("resource query: %v", err)
			}
			if f != nil {
				value = 1
				if t.Text == "__has_embed" {
					if o.limited && o.limit == 0 {
						value = 2
					} else {
						var b [1]byte
						n, readErr := io.ReadFull(f, b[:])
						if n == 0 && errors.Is(readErr, io.EOF) {
							value = 2
						} else if readErr != nil {
							f.Close()
							return nil, t.Pos.Errorf("resource query: %v", readErr)
						}
					}
				}
				f.Close()
			}
		}
		t.Kind, t.Text = PpNumber, strconv.Itoa(value)
		t.synthesize(locBuiltin)
		result = append(result, t)
	}
	return result, nil
}
