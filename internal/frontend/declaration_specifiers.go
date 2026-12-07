package frontend

type cStorage struct {
	kind              string
	goEntry           bool
	threadLocal       bool
	inline            bool
	noReturnSpecifier bool
	constexpr         bool
	alignment         int
	hasAlignment      bool
	standaloneTag     bool
}

// declarationSpecifiers handles storage specifiers interleaved with type
// specifiers. Inferred declarations are recognized before entering this path.
func (p *intParser) declarationSpecifiers(block bool) (CType, cStorage, error) {
	var storage cStorage
	typ, err := p.typeSpecifiers(&storage, block)
	return typ, storage, err
}

func typeQualifier(token string) CQualifier {
	switch token {
	case "const":
		return CConst
	case "restrict":
		return CRestrict
	case "volatile":
		return CVolatile
	case "_Atomic":
		return CAtomic
	}
	return 0
}

func isDeclarationStorage(token string, block bool) bool {
	switch token {
	case "static", "extern", "typedef", "constexpr", "thread_local", "_Thread_local":
		return true
	case "auto", "register":
		return block
	}
	return false
}

func (p *intParser) typeSpecifiers(storage *cStorage, block bool) (CType, error) {
	if err := p.enter(); err != nil {
		return CType{}, err
	}
	defer p.leave()
	startToken := p.at
	start := p.Position()
	allowCleanup := p.specifierCleanupOK
	p.specifierCleanupOK = false
	var typeCleanups []cAttribute
	defer func() { p.specifierCleanups = typeCleanups }()
	var q CQualifier
	var typ CType
	var simple []PpToken
	var typeAttrs []cAttribute
	contextual := false
	bitWidth := 0
	for token := p.peek(); token != ""; token = p.peek() {
		if p.startsAttribute() && p.at != startToken {
			attrs, err := p.attributeSpecifiers()
			if err != nil {
				return CType{}, err
			}
			if allowCleanup {
				var cleanups []cAttribute
				cleanups, attrs = splitCleanup(attrs)
				typeCleanups = append(typeCleanups, cleanups...)
			}
			typeAttrs = append(typeAttrs, attrs...)
			continue
		}
		if storage != nil && (token == "inline" || token == "_Noreturn") {
			if token == "inline" {
				storage.inline = true
			} else {
				storage.noReturnSpecifier = true
			}
			p.at++
			continue
		}
		if storage != nil && (token == "alignas" || token == "_Alignas") {
			alignment, err := p.alignmentSpecifier()
			if err != nil {
				return CType{}, err
			}
			storage.hasAlignment = true
			storage.alignment = max(storage.alignment, alignment)
			continue
		}
		if token == "_Atomic" && p.at+1 < len(p.tokens) && p.tokens[p.at+1].Text == "(" {
			if contextual || bitWidth != 0 || len(simple) != 0 {
				return CType{}, p.Errorf("invalid _Atomic type specifiers")
			}
			p.at++
			var err error
			typ, err = p.parenthesizedCTypeName()
			if err != nil {
				return CType{}, err
			}
			if typ.Qualifiers() != 0 || typ.IsArray() || typ.IsFunction() {
				return CType{}, p.Errorf("_Atomic type name must be unqualified and cannot be an array or function")
			}
			typ, err = qualifyCType(typ, CAtomic)
			if err != nil {
				return CType{}, p.Errorf("%v", err)
			}
			contextual = true
			continue
		}
		if qualifier := typeQualifier(token); qualifier != 0 {
			q |= qualifier
			p.at++
			continue
		}
		if token == "_BitInt" {
			if contextual || bitWidth != 0 {
				return CType{}, p.Errorf("invalid _BitInt type specifiers")
			}
			p.at++
			if err := p.expect("("); err != nil {
				return CType{}, err
			}
			expr, err := p.expression(2)
			if err != nil {
				return CType{}, err
			}
			if !expr.Typ.IsInteger() {
				return CType{}, p.Errorf("_BitInt width requires an integer constant expression")
			}
			value, err := EvaluateIntConstant(expr)
			if err != nil {
				return CType{}, p.Errorf("_BitInt width requires an integer constant expression: %v", err)
			}
			n := exactIntValue(value, expr.Typ)
			if n.Sign() <= 0 || !n.IsInt64() || n.Int64() > BitIntMaxWidth {
				return CType{}, p.Errorf("invalid _BitInt width")
			}
			bitWidth = int(n.Int64())
			if err := p.expect(")"); err != nil {
				return CType{}, err
			}
			continue
		}
		if storage != nil && isDeclarationStorage(token, block) {
			if token == "thread_local" || token == "_Thread_local" {
				if storage.threadLocal {
					return CType{}, p.Errorf("duplicate thread_local specifier")
				}
				storage.threadLocal = true
			} else if token == "constexpr" {
				if storage.constexpr {
					return CType{}, p.Errorf("duplicate constexpr specifier")
				}
				storage.constexpr = true
			} else {
				if storage.kind != "" {
					return CType{}, p.Errorf("multiple storage classes")
				}
				storage.kind = token
			}
			p.at++
			if token == "extern" && p.at < len(p.tokens) && p.tokens[p.at].Kind == ppString {
				if p.peek() != `"Go"` {
					return CType{}, p.Errorf("unsupported extern entry convention %s", p.peek())
				}
				if block {
					return CType{}, p.Errorf(`extern "Go" requires a file-scope function declaration`)
				}
				storage.goEntry = true
				p.at++
			}
			continue
		}
		_, alias := p.typedefType(token)
		if !contextual && bitWidth == 0 && len(simple) == 0 && (isContextualTypeSpecifier(token) || alias) {
			specStart := p.at
			var err error
			typ, err = p.objectTypeUnqualified()
			if err != nil {
				return CType{}, err
			}
			if storage != nil {
				storage.standaloneTag = (token == "struct" || token == "union") && typ.Record.Tag != ""
				if token == "enum" {
					// A definition declares enumerators; a forward declaration
					// must include an explicit underlying type.
					storage.standaloneTag = p.tokens[p.at-1].Text == "}"
					attributeDepth := 0
					for _, spec := range p.tokens[specStart:p.at] {
						switch spec.Text {
						case "[":
							attributeDepth++
						case "]":
							attributeDepth--
						case ":":
							if attributeDepth == 0 {
								storage.standaloneTag = true
							}
						}
					}
				}
			}
			contextual = true
			continue
		}
		if contextual || !isCTypeStart(token) || isContextualTypeSpecifier(token) {
			break
		}
		simple = append(simple, p.tokens[p.at])
		p.at++
	}
	if storage != nil && storage.threadLocal && (storage.constexpr || storage.kind != "" && storage.kind != "static" && storage.kind != "extern") {
		return CType{}, p.Errorf("invalid storage class with thread_local")
	}
	if storage != nil && storage.goEntry && (storage.threadLocal || storage.constexpr) {
		return CType{}, p.Errorf(`extern "Go" requires a function declaration`)
	}
	if bitWidth != 0 {
		unsigned, signed := false, false
		for _, spec := range simple {
			switch spec.Text {
			case "unsigned":
				if unsigned {
					return CType{}, p.Errorf("duplicate unsigned specifier")
				}
				unsigned = true
			case "signed":
				if signed {
					return CType{}, p.Errorf("duplicate signed specifier")
				}
				signed = true
			default:
				return CType{}, p.Errorf("invalid _BitInt type specifiers")
			}
		}
		if signed && unsigned || !unsigned && bitWidth < 2 {
			return CType{}, p.Errorf("invalid _BitInt type specifiers or width")
		}
		typ = bitIntType(bitWidth, unsigned)
	} else if !contextual {
		tp := &intParser{tokens: simple, eof: start, target: p.target}
		var err error
		typ, err = tp.objectTypeUnqualified()
		if err != nil {
			return CType{}, err
		}
	}
	typ, err := qualifyCType(typ, q)
	if err != nil {
		return CType{}, p.Errorf("%v", err)
	}
	context := attributePointer
	if typ.IsFunction() {
		context = attributeFunctionType
	}
	if err := validateAttributes(typeAttrs, context); err != nil {
		return CType{}, err
	}
	return typ, nil
}
