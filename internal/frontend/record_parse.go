package frontend

// isCTypeStart recognizes the declaration specifiers supported by objectType.
func isCTypeStart(s string) bool {
	return s == "const" || s == "restrict" || s == "volatile" || s == "_Atomic" || s == "void" || s == "_BitInt" || isIntegerTypeStart(s) || s == "bool" || s == "_Bool" || s == "float" || s == "double" || s == "_Complex" || s == "_Decimal32" || s == "_Decimal64" || s == "_Decimal128" || isContextualTypeSpecifier(s)
}

func isContextualTypeSpecifier(s string) bool {
	return s == "__nyancc_va_list" || s == "struct" || s == "union" || s == "enum" || s == "typeof" || s == "typeof_unqual"
}

// objectType parses declaration specifiers, including qualifiers in any order.
func (p *intParser) objectType() (CType, error) {
	return p.typeSpecifiers(nil, false)
}

// objectTypeUnqualified parses the underlying specifier and retains tag identity.
func (p *intParser) objectTypeUnqualified() (CType, error) {
	if p.peek() == "__nyancc_va_list" {
		p.at++
		return p.nativeVaListType()
	}
	if p.peek() == "enum" {
		return p.enumSpecifier()
	}
	if typ, ok := p.typedefType(p.peek()); ok {
		p.useTypedef(p.peek(), p.Position())
		p.at++
		return typ, nil
	}
	if p.peek() == "typeof" || p.peek() == "typeof_unqual" {
		return p.typeofSpecifier()
	}
	if p.peek() != "struct" && p.peek() != "union" {
		start := p.at
		counts := map[string]int{}
		for p.at < len(p.tokens) {
			s := p.peek()
			if s != "void" && !isIntegerTypeStart(s) && s != "bool" && s != "_Bool" && s != "float" && s != "double" && s != "_Complex" && s != "_Decimal32" && s != "_Decimal64" && s != "_Decimal128" {
				break
			}
			counts[s]++
			p.at++
		}
		if counts["void"] != 0 {
			if p.at-start != 1 {
				return CType{}, p.Errorf("invalid void type specifiers")
			}
			return TargetVoid, nil
		}
		if counts["bool"]+counts["_Bool"] != 0 {
			if p.at-start != 1 {
				return CType{}, p.Errorf("invalid boolean type specifiers")
			}
			return TargetBool, nil
		}
		if counts["_Decimal32"]+counts["_Decimal64"]+counts["_Decimal128"] != 0 {
			return CType{}, p.Errorf("decimal floating types are unsupported")
		}
		complex := counts["_Complex"]
		if complex > 1 {
			return CType{}, p.Errorf("invalid complex type specifiers")
		}
		if complex != 0 {
			delete(counts, "_Complex")
			if counts["float"] == 1 && p.at-start == 2 {
				return ComplexType(TargetFloat), nil
			}
			if counts["double"] == 1 && p.at-start == 2 {
				return ComplexType(p.target.Double()), nil
			}
			if counts["double"] == 1 && counts["long"] == 1 && p.at-start == 3 {
				if !p.target.HasLongDouble() {
					return CType{}, p.Errorf("long double is unsupported on %s", p.target.Arch)
				}
				return ComplexType(LongDoubleType(p.target)), nil
			}
			return CType{}, p.Errorf("invalid complex type specifiers")
		}
		if counts["float"]+counts["double"] == 0 {
			p.at = start
			return p.integerType()
		}
		if counts["double"] == 1 && counts["long"] == 1 && p.at-start == 2 {
			if !p.target.HasLongDouble() {
				return CType{}, p.Errorf("long double is unsupported on %s", p.target.Arch)
			}
			return LongDoubleType(p.target), nil
		}
		if p.at-start != 1 {
			return CType{}, p.Errorf("invalid floating type specifiers")
		}
		if counts["float"] == 1 {
			return TargetFloat, nil
		}
		return p.target.Double(), nil
	}
	union := p.peek() == "union"
	pack := int(p.tokens[p.at].pack)
	p.at++
	hasAttributes := p.startsAttribute()
	attrs, err := p.attributeSpecifiers()
	if err != nil {
		return CType{}, err
	}
	if err := validateAttributes(attrs, attributeType); err != nil {
		return CType{}, p.Errorf("%v", err)
	}
	name := ""
	namePos := p.Position()
	if p.at < len(p.tokens) && p.tokens[p.at].Kind == ppIdentifier && !isCKeyword(p.peek()) {
		name = p.peek()
		p.at++
	}
	if len(p.tags) == 0 {
		p.tags = append(p.tags, make(map[string]*CRecord))
	}
	current := p.tags[len(p.tags)-1]
	definition := p.peek() == "{"
	if !definition {
		if hasAttributes && p.peek() != ";" {
			return CType{}, p.Errorf("record attributes require a definition or standalone tag declaration")
		}
		for _, attr := range attrs {
			if attr.name == "nodiscard" {
				return CType{}, attr.pos.Errorf("nodiscard attribute requires a type definition")
			}
		}
	}
	if name == "" && !definition {
		return CType{}, p.Errorf("expected record tag or definition")
	}
	var rec *CRecord
	if name != "" {
		// A definition or a standalone tag declaration introduces a tag in
		// this scope; an ordinary reference searches enclosing scopes.
		if definition || p.peek() == ";" {
			rec = current[name]
		} else {
			for i := len(p.tags) - 1; i >= 0; i-- {
				if rec = p.tags[i][name]; rec != nil {
					break
				}
			}
		}
		if rec != nil && (rec.Enum != nil || rec.Union != union) {
			return CType{}, p.Errorf("tag %q declared with a different record kind", name)
		}
	}
	if rec == nil {
		rec = &CRecord{Tag: name, Union: union, Pos: namePos}
		if name != "" {
			current[name] = rec
		}
	}
	p.adviseRecord(rec, attrs)
	if !definition {
		if p.peek() != ";" {
			p.useRecord(rec, p.tokens[max(p.at-1, 0)].Pos)
		}
		return RecordType(rec), nil
	}
	if rec.defining {
		return CType{}, p.Errorf("nested definition of record tag %q", name)
	}
	rec.defining = true
	defer func() { rec.defining = false }()
	p.at++
	if !rec.Complete {
		rec.Pack = pack
	}
	var members []CMember
	memberNames := map[string]struct{}{}
	for p.peek() != "}" {
		if p.peek() == "" {
			return CType{}, p.Errorf("expected closing record brace")
		}
		if p.peek() == "static_assert" || p.peek() == "_Static_assert" {
			if err := p.staticAssertion(); err != nil {
				return CType{}, err
			}
			continue
		}
		attrs, err := p.attributeSpecifiers()
		if err != nil {
			return CType{}, err
		}
		if err := validateAttributes(attrs, attributeDeclaration); err != nil {
			return CType{}, p.Errorf("%v", err)
		}
		start := p.at
		for start < len(p.tokens) {
			switch p.tokens[start].Text {
			case "const", "restrict", "volatile":
				start++
			case "alignas", "_Alignas":
				start++
				if start < len(p.tokens) && p.tokens[start].Text == "(" {
					depth := 0
					for start < len(p.tokens) {
						tok := p.tokens[start].Text
						start++
						if tok == "(" {
							depth++
						}
						if tok == ")" {
							depth--
						}
						if depth == 0 {
							break
						}
					}
				}
			default:
				goto memberSpecifierStart
			}
		}
	memberSpecifierStart:
		anonymousSpecifier := false
		if start < len(p.tokens) && (p.tokens[start].Text == "struct" || p.tokens[start].Text == "union") {
			lookahead := *p
			lookahead.at = start + 1
			if _, err := lookahead.attributeSpecifiers(); err == nil {
				anonymousSpecifier = lookahead.peek() == "{"
			}
		}
		var memberSpecs cStorage
		base, err := p.typeSpecifiers(&memberSpecs, false)
		if err != nil {
			return CType{}, err
		}
		if memberSpecs.kind != "" || memberSpecs.constexpr || memberSpecs.threadLocal {
			return CType{}, p.Errorf("storage class is not allowed on a record member")
		}
		if memberSpecs.inline || memberSpecs.noReturnSpecifier {
			return CType{}, p.Errorf("function specifier is not allowed on a record member")
		}
		if p.peek() == ";" {
			if !anonymousSpecifier {
				return CType{}, p.Errorf("record member declaration requires a declarator")
			}
			if err := checkObjectAlignment(base, memberSpecs.alignment); err != nil {
				return CType{}, p.Errorf("%v", err)
			}
			members = append(members, CMember{Typ: base, Anonymous: true, Alignment: memberSpecs.alignment, HasAlignment: memberSpecs.hasAlignment})
			p.at++
			continue
		}
		for {
			memberName, typ := "", base
			if p.peek() != ":" {
				var err error
				memberName, _, typ, err = p.declarator(base, false)
				if err != nil {
					return CType{}, err
				}
				p.adviseMember(rec, memberName, attrs, p.declaratorAttributes)
			}
			member := CMember{Name: memberName, Typ: typ, Alignment: memberSpecs.alignment, HasAlignment: memberSpecs.hasAlignment}
			if p.peek() == ":" {
				if typ.IsAtomic() {
					return CType{}, p.Errorf("atomic bit-fields are unsupported")
				}
				if memberSpecs.hasAlignment {
					return CType{}, p.Errorf("alignment specifier is not allowed on a bit-field")
				}
				p.at++
				member.BitField = true
				if !typ.IsInteger() {
					return CType{}, p.Errorf("bit-field requires an integer type")
				}
				expr, err := p.expression(2)
				if err != nil {
					return CType{}, err
				}
				if !expr.Typ.IsInteger() {
					return CType{}, p.Errorf("bit-field width requires an integer constant expression")
				}
				value, err := EvaluateIntConstant(expr)
				if err != nil {
					return CType{}, p.Errorf("bit-field width requires an integer constant expression: %v", err)
				}
				n := exactIntValue(value, expr.Typ)
				if n.Sign() < 0 || !n.IsInt64() || n.Int64() > int64(typ.Width) || typ.IsBool() && n.Int64() > 1 || n.Sign() == 0 && memberName != "" {
					return CType{}, p.Errorf("invalid bit-field width")
				}
				member.Bits = int(n.Int64())
			} else if typ.IsVoid() || typ.IsFunction() {
				return CType{}, p.Errorf("invalid record member type")
			}
			if err := checkObjectAlignment(typ, memberSpecs.alignment); err != nil {
				return CType{}, p.Errorf("%v", err)
			}
			if memberName != "" {
				if _, dup := memberNames[memberName]; dup {
					return CType{}, p.Errorf("duplicate record member %q", memberName)
				}
				memberNames[memberName] = struct{}{}
			}
			members = append(members, member)
			if p.peek() != "," {
				break
			}
			p.at++
		}
		if err := p.expect(";"); err != nil {
			return CType{}, err
		}
	}
	p.at++
	if len(members) == 0 {
		return CType{}, p.Errorf("empty record definitions are unsupported")
	}
	if rec.Complete {
		if !sameRecordMembers(rec.Fields, members) {
			return CType{}, p.Errorf("incompatible redeclaration of record tag %q", name)
		}
		return RecordType(rec), nil
	}
	rec.gnuTrailing = p.gnu
	if err := LayoutRecordForTarget(rec, members, p.target); err != nil {
		return CType{}, p.Errorf("invalid record: %v", err)
	}
	return RecordType(rec), nil
}
