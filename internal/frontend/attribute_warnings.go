package frontend

import (
	"fmt"
	"os"
	"slices"
	"strings"
)

// Advisory diagnostics for the deprecated and nodiscard attributes
// (N3220 6.7.13). They are warnings: they never fail translation and never
// influence code generation. The parser records the attributes of each
// declared entity in side tables keyed by entity identity, so no existing
// structure carries them.

type attributeAdvice struct {
	deprecated, nodiscard bool
	deprecatedMessage     string
	nodiscardMessage      string
	// all lists every attribute written on the entity, in order, without
	// repeats (the translation unit exposes it through Attributes).
	all []AttributeInfo
}

// AttributeInfo is one attribute as written: [[prefix::name(args)]] or
// __attribute__((name(args))). Args is the spelling of the argument tokens
// between the parentheses, separated by single spaces (empty without any).
type AttributeInfo struct {
	Prefix, Name string
	GNU          bool // Spelled [[gnu::...]] or __attribute__.
	Args         string
	Pos          SourcePosition
}

func (a attributeAdvice) Any() bool { return a.deprecated || a.nodiscard || len(a.all) != 0 }

func (a *attributeAdvice) merge(lists ...[]cAttribute) {
	for _, list := range lists {
		for _, attr := range list {
			info := AttributeInfo{Prefix: attr.prefix, Name: attr.name, GNU: attr.gnu, Pos: attr.pos}
			var args []string
			for _, tok := range attr.args {
				args = append(args, tok.Text)
			}
			info.Args = strings.Join(args, " ")
			if !slices.ContainsFunc(a.all, func(x AttributeInfo) bool {
				return x.Prefix == info.Prefix && x.Name == info.Name && x.Args == info.Args
			}) {
				a.all = append(a.all, info)
			}
			switch attr.name {
			case "deprecated":
				a.deprecated = true
				if attr.message != "" {
					a.deprecatedMessage = attr.message
				}
			case "nodiscard":
				a.nodiscard = true
				if attr.message != "" {
					a.nodiscardMessage = attr.message
				}
			}
		}
	}
}

type typedefAdviceKey struct {
	depth int // -1 for file scope
	name  string
}

type memberAdviceKey struct {
	record *CRecord
	name   string
}

type attributeAdvisor struct {
	warn        func(string)
	reported    map[string]bool
	functions   map[*IntFunctionDecl]attributeAdvice
	objects     map[*IntObjectDecl]attributeAdvice
	locals      map[int]attributeAdvice
	typedefs    map[typedefAdviceKey]attributeAdvice
	records     map[*CRecord]attributeAdvice
	enums       map[*CEnum]attributeAdvice
	enumerators map[*enumConstant]attributeAdvice
	members     map[memberAdviceKey]attributeAdvice
}

func newAttributeAdvisor(warn func(string)) *attributeAdvisor {
	return &attributeAdvisor{
		warn:        warn,
		reported:    make(map[string]bool),
		functions:   make(map[*IntFunctionDecl]attributeAdvice),
		objects:     make(map[*IntObjectDecl]attributeAdvice),
		locals:      make(map[int]attributeAdvice),
		typedefs:    make(map[typedefAdviceKey]attributeAdvice),
		records:     make(map[*CRecord]attributeAdvice),
		enums:       make(map[*CEnum]attributeAdvice),
		enumerators: make(map[*enumConstant]attributeAdvice),
		members:     make(map[memberAdviceKey]attributeAdvice),
	}
}

// ParseIntTranslationUnitWarn is parseIntTranslationUnitForTargetHosted with a
// sink for advisory attribute warnings; a nil sink writes to standard error.
func ParseIntTranslationUnitWarn(tokens []PpToken, target Target, hosted, gnu bool, warn func(string)) (*IntTranslationUnit, error) {
	return parseIntTranslationUnitAdvised(tokens, target, hosted, gnu, newAttributeAdvisor(warn), nil, false)
}

func (a *attributeAdvisor) report(pos SourcePosition, message string) {
	text := pos.Errorf("%s", message).Error()
	if a.reported[text] {
		return
	}
	a.reported[text] = true
	if a.warn != nil {
		a.warn(text)
	} else {
		fmt.Fprintln(os.Stderr, text)
	}
}

func withMessage(base, message string) string {
	if message == "" {
		return base
	}
	return base + ": " + message
}

func (a *attributeAdvisor) deprecatedUse(advice attributeAdvice, pos SourcePosition, name string) {
	if a == nil || !advice.deprecated {
		return
	}
	a.report(pos, withMessage(fmt.Sprintf("warning: '%s' is deprecated", name), advice.deprecatedMessage))
}

// --- recording ---

func (p *intParser) adviseFunction(decl *IntFunctionDecl, lists ...[]cAttribute) {
	if a := p.advisor; a != nil && decl != nil {
		advice := a.functions[decl]
		advice.merge(lists...)
		if advice.Any() {
			a.functions[decl] = advice
		}
	}
}

func (p *intParser) adviseObject(obj *IntObjectDecl, lists ...[]cAttribute) {
	if a := p.advisor; a != nil && obj != nil {
		advice := a.objects[obj]
		advice.merge(lists...)
		if advice.Any() {
			a.objects[obj] = advice
		}
	}
}

// adviseLocal replaces the advice for a local, so indices reused by a later
// function never inherit stale attributes.
func (p *intParser) adviseLocal(index int, lists ...[]cAttribute) {
	if a := p.advisor; a != nil {
		var advice attributeAdvice
		advice.merge(lists...)
		if advice.Any() {
			a.locals[index] = advice
		} else {
			delete(a.locals, index)
		}
	}
}

// adviseBound records attributes for a block-scope extern/static declaration,
// found through the binding that bindBlockDeclaration just created.
func (p *intParser) adviseBound(name string, lists ...[]cAttribute) {
	if p.advisor == nil || len(p.linkedScopes) == 0 {
		return
	}
	if binding := p.linkedScopes[len(p.linkedScopes)-1][name]; binding != nil {
		p.adviseObject(binding.Object, lists...)
		p.adviseFunction(binding.Callee, lists...)
	}
}

// adviseTypedef records a typedef. File scope accumulates across
// redeclarations; block scope is replaced so a re-entered scope starts clean.
func (p *intParser) adviseTypedef(block bool, name string, lists ...[]cAttribute) {
	a := p.advisor
	if a == nil {
		return
	}
	key := typedefAdviceKey{depth: -1, name: name}
	var advice attributeAdvice
	if block {
		key.depth = len(p.typedefs) - 1
	} else {
		advice = a.typedefs[key]
	}
	advice.merge(lists...)
	if advice.Any() {
		a.typedefs[key] = advice
	} else {
		delete(a.typedefs, key)
	}
}

func (p *intParser) adviseRecord(rec *CRecord, lists ...[]cAttribute) {
	if a := p.advisor; a != nil && rec != nil {
		advice := a.records[rec]
		advice.merge(lists...)
		if advice.Any() {
			a.records[rec] = advice
		}
	}
}

func (p *intParser) adviseEnum(e *CEnum, lists ...[]cAttribute) {
	if a := p.advisor; a != nil && e != nil {
		advice := a.enums[e]
		advice.merge(lists...)
		if advice.Any() {
			a.enums[e] = advice
		}
	}
}

func (p *intParser) adviseEnumerator(c *enumConstant, lists ...[]cAttribute) {
	if a := p.advisor; a != nil && c != nil {
		var advice attributeAdvice
		advice.merge(lists...)
		if advice.Any() {
			a.enumerators[c] = advice
		}
	}
}

func (p *intParser) adviseMember(rec *CRecord, name string, lists ...[]cAttribute) {
	if a := p.advisor; a != nil && rec != nil && name != "" {
		var advice attributeAdvice
		advice.merge(lists...)
		if advice.Any() {
			a.members[memberAdviceKey{rec, name}] = advice
		}
	}
}

// --- deprecated uses ---

func (p *intParser) useLocal(index int, name string, pos SourcePosition) {
	if a := p.advisor; a != nil {
		a.deprecatedUse(a.locals[index], pos, name)
	}
}

func (p *intParser) useBinding(expr *IntExpression, name string, pos SourcePosition) {
	a := p.advisor
	if a == nil || expr == nil {
		return
	}
	if expr.Object != nil {
		a.deprecatedUse(a.objects[expr.Object], pos, name)
	}
	if expr.Callee != nil {
		a.deprecatedUse(a.functions[expr.Callee], pos, name)
	}
}

func (p *intParser) useEnumerator(c *enumConstant, name string, pos SourcePosition) {
	if a := p.advisor; a != nil && c != nil {
		a.deprecatedUse(a.enumerators[c], pos, name)
	}
}

// useTypedef is called when a typedef name has been resolved as a type.
func (p *intParser) useTypedef(name string, pos SourcePosition) {
	a := p.advisor
	if a == nil {
		return
	}
	key := typedefAdviceKey{depth: -1, name: name}
	for i := len(p.typedefs) - 1; i >= 0; i-- {
		if _, ok := p.typedefs[i][name]; ok {
			key.depth = i
			break
		}
	}
	a.deprecatedUse(a.typedefs[key], pos, name)
}

func (p *intParser) useRecord(rec *CRecord, pos SourcePosition) {
	if a := p.advisor; a != nil && rec != nil {
		a.deprecatedUse(a.records[rec], pos, rec.Tag)
	}
}

func (p *intParser) useEnum(e *CEnum, pos SourcePosition) {
	if a := p.advisor; a != nil && e != nil {
		a.deprecatedUse(a.enums[e], pos, e.tag)
	}
}

func (p *intParser) useMember(t CType, name string, pos SourcePosition) {
	a := p.advisor
	if a == nil || !t.IsRecord() || t.Record == nil {
		return
	}
	rec := t.Record
	path := t.memberPath(name)
	for i, index := range path {
		if i == len(path)-1 {
			a.deprecatedUse(a.members[memberAdviceKey{rec, rec.Fields[index].Name}], pos, name)
			return
		}
		rec = rec.Fields[index].Typ.Record
		if rec == nil {
			return
		}
	}
}

// --- nodiscard ---

// discardCheck diagnoses a potentially evaluated expression whose value is
// discarded (expression statement, left operand of a comma, for-clause).
// A cast to void is a different expression and so is exempt.
func (p *intParser) discardCheck(e *IntExpression, pos SourcePosition) {
	a := p.advisor
	for e != nil && a != nil && e.Op == "," {
		e = e.Right
	}
	if a == nil || e == nil || e.Op != "call" {
		return
	}
	if e.Callee != nil {
		if advice := a.functions[e.Callee]; advice.nodiscard {
			a.report(pos, withMessage(fmt.Sprintf("warning: ignoring return value of '%s', declared with attribute nodiscard", e.Callee.Name), advice.nodiscardMessage))
			return
		}
	}
	var advice attributeAdvice
	switch {
	case e.Typ.IsRecord() && e.Typ.Record != nil:
		advice = a.records[e.Typ.Record]
	case e.Typ.Enum != nil:
		advice = a.enums[e.Typ.Enum]
	}
	if advice.nodiscard {
		a.report(pos, withMessage(fmt.Sprintf("warning: ignoring return value of type '%s', declared with attribute nodiscard", e.Typ.Name), advice.nodiscardMessage))
	}
}

// attributeMessage decodes the optional string argument of deprecated and
// nodiscard.
func attributeMessage(args []PpToken, target Target) string {
	if len(args) == 0 {
		return ""
	}
	elem, units, err := decodeCStringLiterals(args, target)
	if err != nil {
		return ""
	}
	var b strings.Builder
	for _, u := range units {
		if u == 0 {
			continue
		}
		if elem.Width <= 8 {
			b.WriteByte(byte(u))
		} else {
			b.WriteRune(rune(u))
		}
	}
	return b.String()
}

func ParseIntTranslationUnitForTargetHosted(tokens []PpToken, target Target, hosted bool) (*IntTranslationUnit, error) {
	return ParseIntTranslationUnitWarn(tokens, target, hosted, false, nil)
}

// FunctionAttributes lists the attributes written on any declaration of fn.
func (u *IntTranslationUnit) FunctionAttributes(fn *IntFunctionDecl) []AttributeInfo {
	if u.advisor == nil {
		return nil
	}
	return u.advisor.functions[fn].all
}

// ObjectAttributes lists the attributes written on any declaration of obj.
func (u *IntTranslationUnit) ObjectAttributes(obj *IntObjectDecl) []AttributeInfo {
	if u.advisor == nil {
		return nil
	}
	return u.advisor.objects[obj].all
}

// TypedefAttributes lists the attributes written on a file-scope typedef.
func (u *IntTranslationUnit) TypedefAttributes(name string) []AttributeInfo {
	if u.advisor == nil {
		return nil
	}
	return u.advisor.typedefs[typedefAdviceKey{depth: -1, name: name}].all
}

// TagAttributes lists the attributes written on a record or enum definition.
func (u *IntTranslationUnit) TagAttributes(t CType) []AttributeInfo {
	if u.advisor == nil {
		return nil
	}
	switch {
	case t.Enum != nil:
		return u.advisor.enums[t.Enum].all
	case t.Record != nil:
		return u.advisor.records[t.Record].all
	}
	return nil
}

// EnumeratorAttributes lists the attributes written on an enumerator.
func (u *IntTranslationUnit) EnumeratorAttributes(e Enumerator) []AttributeInfo {
	if u.advisor == nil || e.constant == nil {
		return nil
	}
	return u.advisor.enumerators[e.constant].all
}
