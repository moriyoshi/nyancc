package frontend

import "math/big"

type CEnum struct {
	tag             string
	pos             SourcePosition // Where the tag was first written.
	order           []string       // Enumerator names in declaration order.
	Base            CType
	fixed, complete bool
	defining        bool
	members         map[string]*enumConstant
}
type enumConstant struct {
	typ   CType
	bits  uint64
	owner *CEnum
}

func (e *enumConstant) expression() *IntExpression {
	return &IntExpression{Op: "literal", Typ: e.typ, Literal: e.bits}
}
func (e *CEnum) baseWithQual(q CQualifier) CType { t := e.Base; t.Qual = q; return t }

// EnumType is the type of the enum e.
func EnumType(e *CEnum) CType { return enumType(e) }

// Complete reports an enum with its constants defined (or a fixed underlying type).
func (e *CEnum) Complete() bool { return e.complete }

func enumType(e *CEnum) CType {
	t := e.Base
	t.Name = "enum"
	if e.tag != "" {
		t.Name += " " + e.tag
	}
	t.Enum = e
	return t
}
func (p *intParser) trimEnumScopes() {
	if len(p.enumScopes) > len(p.tags) {
		p.enumScopes = p.enumScopes[:len(p.tags)]
	}
}
func (p *intParser) enumAtScope(i int, name string) *enumConstant {
	if i >= 0 && i < len(p.enumScopes) {
		return p.enumScopes[i][name]
	}
	return nil
}
func (p *intParser) currentEnumScope() map[string]*enumConstant {
	for len(p.enumScopes) < len(p.tags) {
		p.enumScopes = append(p.enumScopes, make(map[string]*enumConstant))
	}
	return p.enumScopes[len(p.enumScopes)-1]
}
func enumFits(n *big.Int, t CType) bool {
	if t.IsBool() {
		return n.Sign() >= 0 && n.Cmp(big.NewInt(1)) <= 0
	}
	if t.Unsigned {
		return n.Sign() >= 0 && n.BitLen() <= t.Width
	}
	max := new(big.Int).Lsh(big.NewInt(1), uint(t.Width-1))
	min := new(big.Int).Neg(new(big.Int).Set(max))
	return n.Cmp(min) >= 0 && n.Cmp(max) < 0
}
func (p *intParser) enumSpecifier() (CType, error) {
	p.at++
	attrs, err := p.attributeSpecifiers()
	if err != nil {
		return CType{}, err
	}
	if err := validateAttributes(attrs, attributeType); err != nil {
		return CType{}, err
	}
	name := ""
	namePos := p.Position()
	if p.at < len(p.tokens) && p.tokens[p.at].Kind == ppIdentifier && !isCKeyword(p.peek()) {
		name = p.peek()
		p.at++
	}
	fixed := false
	var base CType
	if p.peek() == ":" {
		colon := p.at
		p.at++
		var err error
		base, err = p.objectType()
		if name != "" && (err != nil || p.peek() != "{" && p.peek() != ";") {
			// A named enum specifier whose colon does not introduce the
			// enum-type-specifier of a definition or standalone declaration
			// (for example the generic association "enum E: expr") refers
			// to the existing type.
			p.at = colon
			base = CType{}
		} else {
			if err != nil {
				return CType{}, err
			}
			if !base.IsInteger() || base.Enum != nil || base.BitPrecise {
				return CType{}, p.Errorf("enum underlying type must be a non-bit-precise, non-enumeration integer type")
			}
			base = base.Unqualified()
			fixed = true
		}
	}
	definition := p.peek() == "{"
	if !definition {
		for _, a := range attrs {
			if a.name == "nodiscard" {
				return CType{}, a.pos.Errorf("nodiscard requires an enum definition")
			}
		}
	}
	if name == "" && !definition {
		return CType{}, p.Errorf("expected enum tag or definition")
	}
	if len(p.tags) == 0 {
		p.tags = append(p.tags, make(map[string]*CRecord))
	}
	var entry *CRecord
	if name != "" {
		if definition || (fixed && p.peek() == ";") {
			entry = p.tags[len(p.tags)-1][name]
		} else {
			for i := len(p.tags) - 1; i >= 0; i-- {
				if entry = p.tags[i][name]; entry != nil {
					break
				}
			}
		}
	}
	if entry != nil && entry.Enum == nil {
		return CType{}, p.Errorf("tag %q has a different kind", name)
	}
	var e *CEnum
	if entry != nil {
		e = entry.Enum
		if fixed && (!e.fixed || !CompatibleCType(base, e.Base)) {
			return CType{}, p.Errorf("inconsistent enum underlying type")
		}
	} else {
		if !definition && !fixed {
			return CType{}, p.Errorf("unknown enum tag %q", name)
		}
		e = &CEnum{tag: name, pos: namePos, Base: base, fixed: fixed}
		if name != "" {
			p.tags[len(p.tags)-1][name] = &CRecord{Enum: e}
		}
	}
	p.adviseEnum(e, attrs)
	if !definition {
		if p.peek() != ";" {
			p.useEnum(e, p.tokens[max(p.at-1, 0)].Pos)
		}
		if fixed && p.peek() != ";" {
			return CType{}, p.Errorf("fixed enum specifier requires a standalone declaration or definition")
		}
		if !fixed && !e.fixed && !e.complete {
			return CType{}, p.Errorf("incomplete enum type")
		}
		return enumType(e), nil
	}
	if e.fixed && !fixed {
		return CType{}, p.Errorf("enum definition must specify its fixed underlying type")
	}
	if e.defining {
		return CType{}, p.Errorf("nested definition of enum tag %q", name)
	}
	e.defining = true
	defer func() { e.defining = false }()
	p.at++
	scope := p.currentEnumScope()
	members := map[string]*enumConstant{}
	var order []string
	var logged []Enumerator
	fileScope := p.prototypeDepth == 0 && len(p.scopes) == 0
	allInt := true
	var previous *big.Int
	var previousType CType
	for {
		pos := p.Position()
		member, err := p.identifier()
		if err != nil {
			return CType{}, err
		}
		attrs, err := p.attributeSpecifiers()
		if err != nil {
			return CType{}, err
		}
		if err := validateAttributes(attrs, attributeDeclaration); err != nil {
			return CType{}, err
		}
		if _, ok := members[member]; ok {
			return CType{}, pos.Errorf("duplicate enumerator %q", member)
		}
		prior := scope[member]
		if prior != nil && prior.owner != e {
			return CType{}, pos.Errorf("conflicting enumerator %q", member)
		}
		if p.prototypeDepth > 0 {
			// The parameter list has its own ordinary-identifier scope.
			// Declarations in enclosing blocks or at file scope can be hidden.
			for _, param := range p.params {
				if param.Name == member {
					return CType{}, pos.Errorf("conflicting enumerator %q", member)
				}
			}
		} else if len(p.scopes) > 0 {
			if len(p.scopes) == 1 {
				for _, param := range p.params {
					if param.Name == member {
						return CType{}, pos.Errorf("conflicting enumerator %q", member)
					}
				}
			}
			i := len(p.scopes) - 1
			if _, ok := p.scopes[i][member]; ok {
				return CType{}, pos.Errorf("conflicting enumerator %q", member)
			}
			if _, ok := p.linkedScopes[i][member]; ok {
				return CType{}, pos.Errorf("conflicting enumerator %q", member)
			}
			if _, ok := p.typedefs[i][member]; ok {
				return CType{}, pos.Errorf("conflicting enumerator %q", member)
			}
		} else {
			if _, ok := p.fileTypedefs[member]; ok {
				return CType{}, pos.Errorf("conflicting enumerator %q", member)
			}
			if _, ok := p.objects[member]; ok {
				return CType{}, pos.Errorf("conflicting enumerator %q", member)
			}
			if _, ok := p.functions[member]; ok {
				return CType{}, pos.Errorf("conflicting enumerator %q", member)
			}
		}
		var n *big.Int
		typ := TargetIntType
		if p.peek() == "=" {
			p.at++
			expr, err := p.expression(1)
			if err != nil {
				return CType{}, err
			}
			if !expr.Typ.IsInteger() {
				return CType{}, pos.Errorf("enumerator requires an integer constant expression")
			}
			bits, err := EvaluateIntConstant(expr)
			if err != nil {
				return CType{}, pos.Errorf("invalid enumerator: %v", err)
			}
			n = exactIntValue(bits, expr.Typ)
			typ = expr.Typ
			if enumFits(n, TargetIntType) && !e.fixed {
				typ = TargetIntType
			}
		} else if previous == nil {
			n = big.NewInt(0)
		} else {
			n = new(big.Int).Add(previous, big.NewInt(1))
			typ = previousType
			if !enumFits(n, typ) {
				if typ.Unsigned {
					typ = p.target.ULongLong()
				} else {
					typ = p.target.LongLong()
				}
				if !enumFits(n, typ) {
					return CType{}, pos.Errorf("enumerator value is too large")
				}
			}
		}
		if e.fixed {
			if !enumFits(n, e.Base) {
				return CType{}, pos.Errorf("enumerator value outside underlying type")
			}
			typ = enumType(e)
		}
		if prior != nil {
			// A redeclared enumeration constant retains its previously declared
			// type while the new enumerator list is being processed.
			typ = prior.typ
		}
		if !enumFits(n, TargetIntType) {
			allInt = false
		}
		bits := new(big.Int).Mod(new(big.Int).Set(n), intModulus(typ)).Uint64()
		v := &enumConstant{typ: typ, bits: bits, owner: e}
		if prior != nil && (exactIntValue(prior.bits, prior.typ).Cmp(n) != 0) {
			return CType{}, pos.Errorf("conflicting redeclaration of enumerator %q", member)
		}
		p.adviseEnumerator(v, attrs)
		members[member] = v
		order = append(order, member)
		if fileScope {
			logged = append(logged, Enumerator{Name: member, Pos: pos, Enum: e, constant: v})
		}
		scope[member] = v
		previous = n
		previousType = typ
		if p.peek() != "," {
			break
		}
		p.at++
		if p.peek() == "}" {
			break
		}
	}
	if err := p.expect("}"); err != nil {
		return CType{}, err
	}
	if e.complete {
		if len(e.members) != len(members) {
			return CType{}, p.Errorf("enum redeclaration has different members")
		}
		for n := range e.members {
			if members[n] == nil {
				return CType{}, p.Errorf("enum redeclaration has different members")
			}
		}
	}
	if !e.fixed {
		for _, candidate := range []CType{TargetIntType, TargetUInt, p.target.Long(), p.target.ULong(), p.target.LongLong(), p.target.ULongLong()} {
			ok := true
			for _, v := range members {
				if !enumFits(exactIntValue(v.bits, v.typ), candidate) {
					ok = false
					break
				}
			}
			if ok {
				e.Base = candidate
				break
			}
		}
		if e.Base.Width == 0 {
			return CType{}, p.Errorf("enumeration values have no supported compatible type")
		}
	}
	e.complete = true
	e.members = members
	e.order = order
	p.enumLog = append(p.enumLog, logged...)
	for _, v := range members {
		value := exactIntValue(v.bits, v.typ)
		if e.fixed || !allInt {
			v.typ = enumType(e)
		} else {
			v.typ = TargetIntType
		}
		v.bits = new(big.Int).Mod(value, intModulus(v.typ)).Uint64()
	}
	return enumType(e), nil
}

func compatibleEnum(a, b *CEnum, external bool) bool {
	if a.tag != b.tag || (a.tag == "" && !external) ||
		a.fixed != b.fixed || (a.fixed && !sameCType(a.Base, b.Base)) {
		return false
	}
	if external && a.tag != "" && (!a.complete || !b.complete) {
		return true
	}
	if !a.fixed && (!a.complete || !b.complete) {
		return false
	}
	if len(a.members) != len(b.members) {
		return false
	}
	for name, x := range a.members {
		y := b.members[name]
		if y == nil || exactIntValue(x.bits, x.typ).Cmp(exactIntValue(y.bits, y.typ)) != 0 {
			return false
		}
	}
	return true
}

// Tag is the enum's tag ("" for an anonymous enum).
func (e *CEnum) Tag() string { return e.tag }

// Pos is where the tag was first written (zero for an anonymous enum).
func (e *CEnum) Pos() SourcePosition { return e.pos }

// EnumConstant is one enumeration constant of a complete enum.
type EnumConstant struct {
	Name  string
	Value *big.Int
}

// Constants lists the enumeration constants in declaration order.
func (e *CEnum) Constants() []EnumConstant {
	out := make([]EnumConstant, 0, len(e.order))
	for _, name := range e.order {
		c := e.members[name]
		if c == nil {
			continue
		}
		out = append(out, EnumConstant{Name: name, Value: exactIntValue(c.bits, c.typ)})
	}
	return out
}

// Enumerator is an enumeration constant declared at file scope.
type Enumerator struct {
	Name     string
	Pos      SourcePosition
	Enum     *CEnum
	constant *enumConstant
}

// Value is the constant's value.
func (e Enumerator) Value() *big.Int { return exactIntValue(e.constant.bits, e.constant.typ) }

// Type is the type of the constant in expressions (int or the enum).
func (e Enumerator) Type() CType { return e.constant.typ }
