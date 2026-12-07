package frontend

import "context"

type IntFunctionDecl struct {
	GoEntry                   bool
	InlineDefinition          bool
	inlineSpecified           bool
	fileDeclarationSeen       bool
	allFileDeclarationsInline bool
	inlineViolation           error
	Noreturn                  bool
	// ParamNames are the parameter names of the last declaration that named
	// them (the definition's when there is one); nil when none did.
	ParamNames               []string
	GoABI                    bool           // [[nyancc::go_abi]] on every declaration (go_abi.go).
	GoABIPos                 SourcePosition // The first attribute.
	ChainCallee              bool           // a nyancc C function a go_abi body may call through the gate
	GoABICtx, GoABIMayUnwind bool           // of the definition, set at link time (go_abi_unwind.go)
	GoCallout                *GoCallout     // Resolved at link time: an undefined extern "Go" prototype supplied by NativeSymbols.GoFunctions.
	Name                     string
	Pos                      SourcePosition
	Result                   TargetInt
	Params                   []TargetInt
	Variadic                 bool
	Internal                 bool
	Definition               *IntFunction
	// signal records the async-signal-safety attributes of every declaration
	// of the function (signal_safety.go).
	Signal SignalAttributes
}

type IntObjectDecl struct {
	objectAlignment
	ThreadLocal        bool
	functionNameObject bool
	// stringLiteral: storage of a string literal (read-only data).
	stringLiteral     bool
	alignedDefinition bool
	constant          *constexprValue
	Name              string
	Pos               SourcePosition
	Typ               TargetInt
	Internal          bool
	tentative         bool
	Initializer       *IntExpression
	ArrayInit         []CInitElement
}

type IntTranslationUnit struct {
	Declarations []*IntFunctionDecl
	Objects      []*IntObjectDecl
	// File-scope tags and typedefs, for tools that look records up by name.
	FileTags     map[string]*CRecord
	FileTypedefs map[string]CType
	// Target is the target the unit was parsed for.
	Target Target
	// Enumerators are the file-scope enumeration constants in declaration
	// order (also those of anonymous enums, which FileTags cannot reach).
	Enumerators []Enumerator
	// TypedefPos is where each file-scope typedef name was declared;
	// TypedefOf names the typedef a declaration was written in terms of
	// ("typedef size_t T;" gives T -> size_t), when it was one.
	TypedefPos map[string]SourcePosition
	TypedefOf  map[string]string
	// Complete is false when parsing stopped at an error: the unit holds the
	// declarations before it.
	Complete bool
	advisor  *attributeAdvisor
	// ucontextNoSigmask: the unit was compiled with SourceOptions.UContextNoSigmask.
	UcontextNoSigmask bool
	// unwindLongjmp: the unit was compiled with SourceOptions.UnwindLongjmp.
	UnwindLongjmp bool
	// warn is the sink of the warnings of whole-program checks (SourceOptions.Warning); nil writes to standard error.
	Warn func(string)
}

// gnuKeywordAlias maps the GNU spellings of standard keywords to the
// standard ones. __extension__ is dropped where the tokens are read.
var gnuKeywordAlias = map[string]string{
	"__signed": "signed", "__signed__": "signed",
	"__const": "const", "__const__": "const",
	"__volatile": "volatile", "__volatile__": "volatile",
	"__inline": "inline", "__inline__": "inline",
	"__restrict": "restrict", "__restrict__": "restrict",
	"__typeof": "typeof", "__typeof__": "typeof",
	"__alignof": "alignof", "__alignof__": "alignof",
}

func ParseIntTranslationUnit(tokens []PpToken) (*IntTranslationUnit, error) {
	return ParseIntTranslationUnitForTarget(tokens, HostTarget())
}

func ParseIntTranslationUnitForTarget(tokens []PpToken, target Target) (*IntTranslationUnit, error) {
	return ParseIntTranslationUnitForTargetHosted(tokens, target, false)
}

// ParseOptions are the options of ParseIntTranslationUnitOptions.
type ParseOptions struct {
	Hosted, GNU bool
	// Warn receives advisory warnings (nil: standard error).
	Warn func(string)
	// Context ends the parse early; see SourceOptions.Context.
	Context context.Context
}

// ParseIntTranslationUnitOptions parses preprocessed tokens. When the parse
// stops at an error it returns both the error and the unit built so far (its
// Complete field is false); the other entry points return a nil unit.
func ParseIntTranslationUnitOptions(tokens []PpToken, target Target, o ParseOptions) (unit *IntTranslationUnit, err error) {
	defer recoverCanceled(&err)
	return parseIntTranslationUnitAdvised(tokens, target, o.Hosted, o.GNU, newAttributeAdvisor(o.Warn), o.Context, true)
}

func parseIntTranslationUnitAdvised(tokens []PpToken, target Target, hosted, gnu bool, advisor *attributeAdvisor, ctx context.Context, partial bool) (result *IntTranslationUnit, err error) {
	p := &intParser{gnu: gnu, advisor: advisor, hosted: hosted, target: target, functions: make(map[string]*IntFunctionDecl), objects: make(map[string]*IntObjectDecl), tags: []map[string]*CRecord{make(map[string]*CRecord)}, fileTypedefs: make(map[string]CType), typedefPos: make(map[string]SourcePosition), typedefOf: make(map[string]string), check: checkpoint{ctx: ctx}}
	p.tokens = make([]PpToken, 0, len(tokens))
	for _, t := range tokens {
		if t.Kind == PpEOF {
			p.eof = t.Pos
		} else if t.Kind != PpNewline {
			if gnu && t.Kind == ppIdentifier {
				// GNU alternate keywords (glibc and Linux headers use them).
				if t.Text == "__extension__" {
					continue
				}
				if alias, ok := gnuKeywordAlias[t.Text]; ok {
					t.Text = alias
				} else if alias, ok := gnuTokenAlias[t.Text]; ok {
					t.Text = alias
				}
			}
			p.tokens = append(p.tokens, t)
		}
	}
	p.linkedObjects = make(map[string]*IntObjectDecl)
	p.linkedFunctions = make(map[string]*IntFunctionDecl)
	unit := &IntTranslationUnit{Target: target, advisor: advisor}
	defer func() {
		unit.Enumerators, unit.TypedefPos, unit.TypedefOf = p.enumLog, p.typedefPos, p.typedefOf
		if len(p.tags) > 0 {
			unit.FileTags = p.tags[0]
		}
		unit.FileTypedefs = p.fileTypedefs
		if err != nil && partial {
			result = unit
		}
	}()
	for p.at < len(p.tokens) {
		p.check.tick()
		if p.tokens[p.at].Kind == ppPragma {
			p.consumeFenvPragma()
			continue
		}
		if p.gnu && p.tokens[p.at].Text == ";" {
			// Extra ';' between external declarations (a GNU/POSIX-era
			// extension that macro-generated declarations rely on).
			p.at++
			continue
		}
		p.inlineAudit = nil
		attributed := p.startsAttribute()
		attrs, err := p.attributeSpecifiers()
		if err != nil {
			return nil, err
		}
		if attributed && p.peek() == ";" {
			if _, err := p.attributeDeclaration(attrs); err != nil {
				return nil, err
			}
			continue
		}
		if p.startsAutoInference() {
			if err := validateAttributes(attrs, attributeDeclaration); err != nil {
				return nil, err
			}
			if err := p.autoFileDeclaration(unit); err != nil {
				return nil, err
			}
			continue
		}
		if p.peek() == "static_assert" || p.peek() == "_Static_assert" {
			if attributed {
				return nil, p.Errorf("static assertion does not accept attributes")
			}
			if err := p.staticAssertion(); err != nil {
				return nil, err
			}
			continue
		}
		specStart := p.at
		result, specifiers, err := p.declarationSpecifiers(false)
		if err != nil {
			return nil, err
		}
		originName := ""
		if p.at == specStart+2 && p.tokens[specStart].Text == "typedef" {
			if _, known := p.fileTypedefs[p.tokens[specStart+1].Text]; known {
				originName = p.tokens[specStart+1].Text
			}
		}
		if specifiers.constexpr {
			if specifiers.inline || specifiers.noReturnSpecifier {
				return nil, p.Errorf("function specifier requires a function declaration")
			}
			if err := validateAttributes(attrs, attributeDeclaration); err != nil {
				return nil, err
			}
			if _, err := p.typedConstexprDeclaration(result, specifiers, unit); err != nil {
				return nil, err
			}
			continue
		}
		storage := specifiers.kind
		if p.peek() == ";" {
			if specifiers.inline || specifiers.noReturnSpecifier {
				return nil, p.Errorf("function specifier requires a function declaration")
			}
			if !specifiers.standaloneTag || storage != "" || specifiers.threadLocal || specifiers.hasAlignment || attributed {
				return nil, p.Errorf("declaration requires a declarator")
			}
			p.at++
			continue
		}
		name, pos, declaredType, err := p.declarator(result, false)
		if err != nil {
			return nil, err
		}
		if storage == "typedef" {
			if specifiers.inline || specifiers.noReturnSpecifier {
				return nil, pos.Errorf("function specifier requires a function declaration")
			}
			if err := validateAttributes(attrs, attributeDeclaration); err != nil {
				return nil, err
			}
			if err := specifiers.checkAlignment(declaredType); err != nil {
				return nil, pos.Errorf("%v", err)
			}
			for {
				if err := validateAttributes(p.declaratorAttributes, attributeDeclaration); err != nil {
					return nil, err
				}
				if declaredType.isVariablyModified() {
					return nil, pos.Errorf("variably modified typedef requires block scope")
				}
				if p.enumAtScope(0, name) != nil {
					return nil, pos.Errorf("conflicting declaration of %q", name)
				}
				if p.peek() == "=" {
					return nil, p.Errorf("typedef initializers are unsupported")
				}
				if _, ok := p.objects[name]; ok {
					return nil, pos.Errorf("conflicting declaration of %q", name)
				}
				if _, ok := p.functions[name]; ok {
					return nil, pos.Errorf("conflicting declaration of %q", name)
				}
				if prior, ok := p.fileTypedefs[name]; ok && !sameCType(prior, declaredType) {
					return nil, pos.Errorf("conflicting typedef of %q", name)
				}
				p.fileTypedefs[name] = declaredType
				if _, seen := p.typedefPos[name]; !seen {
					p.typedefPos[name] = pos
				}
				if originName != "" && originName != name && sameCType(declaredType, result) {
					p.typedefOf[name] = originName
				}
				p.adviseTypedef(false, name, attrs, p.declaratorAttributes)
				if p.peek() != "," {
					break
				}
				p.at++
				name, pos, declaredType, err = p.declarator(result, false)
				if err != nil {
					return nil, err
				}
			}
			if err := p.expect(";"); err != nil {
				return nil, err
			}
			continue
		}
		inDeclaratorList := false
	declaratorDispatch:
		if declaredType.isVariablyModified() {
			return nil, pos.Errorf("variably modified identifier requires block scope and no linkage")
		}
		if _, ok := p.fileTypedefs[name]; ok {
			return nil, pos.Errorf("conflicting declaration of %q", name)
		}
		if p.enumAtScope(0, name) != nil {
			return nil, pos.Errorf("conflicting declaration of %q", name)
		}
		if !declaredType.IsFunction() {
			if specifiers.goEntry {
				return nil, pos.Errorf(`extern "Go" requires a function declaration`)
			}
			if specifiers.inline || specifiers.noReturnSpecifier {
				return nil, pos.Errorf("function specifier requires a function declaration")
			}
			for {
				if err := validateAttributes(attrs, attributeDeclaration); err != nil {
					return nil, err
				}
				if err := specifiers.checkAlignment(declaredType); err != nil {
					return nil, pos.Errorf("%v", err)
				}
				if declaredType.isVariablyModified() {
					return nil, pos.Errorf("variably modified identifier requires block scope and no linkage")
				}
				if p.enumAtScope(0, name) != nil {
					return nil, pos.Errorf("conflicting declaration of %q", name)
				}
				if declaredType.IsVoid() {
					return nil, pos.Errorf("object cannot have void type")
				}
				if _, ok := p.fileTypedefs[name]; ok {
					return nil, pos.Errorf("conflicting declaration of %q", name)
				}
				if _, exists := p.linkedFunctions[name]; exists {
					return nil, pos.Errorf("integer function: %q previously declared as a function", name)
				}
				obj, fileDeclaration := p.objects[name]
				if !fileDeclaration {
					obj = p.linkedObjects[name]
					if obj != nil {
						p.objects[name] = obj
					}
				}
				if obj != nil {
					if obj.ThreadLocal != specifiers.threadLocal {
						return nil, pos.Errorf("conflicting thread_local declaration of %q", name)
					}
					if !CompatibleCType(obj.Typ, declaredType) {
						return nil, pos.Errorf("integer function: conflicting declaration of %q", name)
					}
					if fileDeclaration {
						declaredType = compositeCType(obj.Typ, declaredType)
					}
					obj.Typ = declaredType
					if (storage == "static" && !obj.Internal) || (storage == "" && obj.Internal) {
						return nil, pos.Errorf("integer function: conflicting linkage of %q", name)
					}
				} else {
					obj = &IntObjectDecl{Name: name, Pos: pos, Typ: declaredType, Internal: storage == "static", ThreadLocal: specifiers.threadLocal}
					p.objects[name] = obj
					p.linkedObjects[name] = obj
					unit.Objects = append(unit.Objects, obj)
				}
				p.adviseObject(obj, attrs, p.declaratorAttributes)
				hasInitializer := p.peek() == "="
				definition := hasInitializer || specifiers.threadLocal && storage != "extern"
				if definition && hasObjectInitializer(obj) {
					return nil, pos.Errorf("integer function: duplicate definition of %q", name)
				}
				// An internal-linkage tentative definition must be complete at
				// this declaration, even if a later declaration completes it.
				if obj.Internal && storage != "extern" && !definition && declaredType.Size() == 0 {
					return nil, pos.Errorf("internal tentative object %q has incomplete type", name)
				}
				if err := obj.objectAlignment.merge(specifiers.objectAlignment()); err != nil {
					return nil, pos.Errorf("%q: %v", name, err)
				}
				if definition {
					if hasInitializer {
						p.at++
						if err := p.staticObjectInitializer(obj); err != nil {
							return nil, err
						}
					} else {
						// A file-scope thread_local declaration is an external
						// definition (6.9.3p1) and defaults to zero.
						obj.ArrayInit = []CInitElement{}
					}
					obj.tentative = false
					obj.alignedDefinition = specifiers.hasAlignment
				} else if storage != "extern" && !hasObjectInitializer(obj) {
					obj.tentative = true
					obj.alignedDefinition = obj.alignedDefinition || specifiers.hasAlignment
				}
				if p.peek() != "," {
					break
				}
				inDeclaratorList = true
				p.at++
				name, pos, declaredType, err = p.declarator(result, false)
				if err != nil {
					return nil, err
				}
				if declaredType.IsFunction() {
					goto declaratorDispatch
				}
			}
			if err = p.expect(";"); err != nil {
				return nil, err
			}
			continue
		}
		if err := p.checkHostedMainSpecifier(name, pos, specifiers); err != nil {
			return nil, err
		}
		if specifiers.threadLocal {
			return nil, pos.Errorf("function cannot be thread_local")
		}
		if err := validateAttributes(attrs, attributeFunction); err != nil {
			return nil, err
		}
		if err := specifiers.checkAlignment(declaredType); err != nil {
			return nil, pos.Errorf("%v", err)
		}
		noreturn := hasNoReturnAttribute(attrs) || hasNoReturnAttribute(p.declaratorAttributes)
		goABIAttr := goABIAttribute(attrs, p.declaratorAttributes)
		if goABIAttr != nil {
			if err := p.checkGoABIDeclaration(goABIAttr, name, pos, declaredType, specifiers, inDeclaratorList); err != nil {
				return nil, err
			}
		}
		baseType := result
		result = declaredType.Function.Result
		params := declaredType.Function.Params
		variadic := declaredType.Function.Variadic
		if _, exists := p.linkedObjects[name]; exists {
			return nil, pos.Errorf("integer function: %q previously declared as an object", name)
		}
		p.tags = append(p.tags, make(map[string]*CRecord))
		decl, fileDeclaration := p.functions[name]
		if !fileDeclaration {
			decl = p.linkedFunctions[name]
			if decl != nil {
				p.functions[name] = decl
			}
		}
		if decl != nil {
			if noreturn && !decl.Noreturn {
				return nil, pos.Errorf("first declaration of %q must specify noreturn", name)
			}
			if err := checkGoABIAgreement(decl, goABIAttr, name, pos); err != nil {
				return nil, err
			}
			if !CompatibleCType(decl.Result, result) || len(decl.Params) != len(params) || decl.Variadic != variadic {
				return nil, pos.Errorf("integer function: conflicting declaration of %q", name)
			}
			for i := range params {
				if !CompatibleCType(decl.Params[i].Unqualified(), params[i].Typ.Unqualified()) {
					return nil, pos.Errorf("integer function: conflicting declaration of %q", name)
				}
				typ := params[i].Typ
				if fileDeclaration {
					typ = compositeCType(decl.Params[i], typ)
				}
				decl.Params[i] = typ
			}
			if fileDeclaration {
				decl.Result = compositeCType(decl.Result, result)
			} else {
				decl.Result = result
			}
			if storage == "static" && !decl.Internal {
				return nil, pos.Errorf("integer function: conflicting linkage of %q", name)
			}
		} else {
			decl = &IntFunctionDecl{Name: name, Pos: pos, Result: result, Variadic: variadic, Internal: storage == "static", Noreturn: noreturn}
			if goABIAttr != nil {
				decl.GoABI, decl.GoABIPos = true, goABIAttr.tok.Pos
			}
			for _, param := range params {
				decl.Params = append(decl.Params, param.Typ)
			}
			p.functions[name] = decl
			p.linkedFunctions[name] = decl
			unit.Declarations = append(unit.Declarations, decl)
		}
		if names := paramNames(params); names != nil && (decl.ParamNames == nil || p.peek() == "{") {
			decl.ParamNames = names
		}
		if specifiers.goEntry {
			if decl.Internal {
				return nil, pos.Errorf(`extern "Go" function %q requires external linkage`, name)
			}
			decl.GoEntry = true
		}
		p.adviseFunction(decl, attrs, p.declaratorAttributes)
		if err := p.noteSignalAttributes(decl, attrs, p.declaratorAttributes); err != nil {
			return nil, err
		}
		if err := p.checkGoABIDecl(decl); err != nil {
			return nil, err
		}
		decl.inlineSpecified = decl.inlineSpecified || specifiers.inline
		if !decl.fileDeclarationSeen {
			decl.fileDeclarationSeen = true
			decl.allFileDeclarationsInline = true
		}
		decl.allFileDeclarationsInline = decl.allFileDeclarationsInline && specifiers.inline && storage != "extern"
		decl.InlineDefinition = decl.Definition != nil && !decl.Internal && decl.allFileDeclarationsInline
		if p.peek() == ";" || p.peek() == "," {
			more := p.peek() == ","
			p.at++
			p.tags = p.tags[:len(p.tags)-1]
			p.trimEnumScopes()
			p.params = nil
			if more {
				inDeclaratorList = true
				result = baseType
				name, pos, declaredType, err = p.declarator(result, false)
				if err != nil {
					return nil, err
				}
				goto declaratorDispatch
			}
			continue
		}
		if p.peek() != "{" {
			return nil, p.Errorf("expected function body block or declaration semicolon")
		}
		if inDeclaratorList {
			return nil, pos.Errorf("function definition cannot appear in a declarator list")
		}
		// A function type supplied by a typedef does not make the
		// identifier itself a function declarator in a definition.
		if baseType.IsFunction() && baseType.Function == declaredType.Function {
			return nil, pos.Errorf("function definition requires a function declarator")
		}
		if decl.Definition != nil {
			return nil, pos.Errorf("integer function: duplicate definition of %q", name)
		}
		if result.IsRecord() && result.Size() == 0 {
			return nil, pos.Errorf("function definition has incomplete return type")
		}
		for _, param := range params {
			if pos := param.registerAddress; pos != nil && *pos != (SourcePosition{}) {
				return nil, pos.Errorf("cannot take address of a register object")
			}
			for _, bound := range param.Bounds {
				if bound.Expr == nil {
					return nil, pos.Errorf("function definition parameter cannot specify a star array bound")
				}
			}
			if param.Typ.IsRecord() && param.Typ.Size() == 0 {
				return nil, pos.Errorf("function definition has incomplete parameter type")
			}
		}
		p.params, p.locals, p.scopes, p.occupiedScopes = params, nil, nil, nil
		p.vaArgRecords = nil
		p.bindParameterCompoundLiterals(params)
		p.labels, p.gotos = make(map[string]SourcePosition), nil
		p.vmIdentifiers, p.vmNextID = nil, 0
		p.hasCleanup = false
		p.allocaListLocal = 0
		p.vmLabelScopes = make(map[string]map[int]string)
		p.inVariadicFunction = variadic
		p.currentFunctionName, p.functionNameObject = name, nil
		paramCleanups, err := p.parameterCleanups(params, pos)
		if err != nil {
			return nil, err
		}
		block, err := p.compoundStatement(declaredType.Function.parameterScope)
		p.currentFunctionName, p.functionNameObject = "", nil
		p.inVariadicFunction = false
		if err != nil {
			return nil, err
		}
		for _, ref := range p.gotos {
			if _, ok := p.labels[ref.name]; !ok {
				return nil, ref.pos.Errorf("goto to undefined label %q", ref.name)
			}
			if name, ok := vmScopeEntered(ref.vmScope, p.vmLabelScopes[ref.name]); ok {
				return nil, ref.pos.Errorf("goto enters %s", describeScopeEntered(name))
			}
		}
		if err := p.coerceReturns(block, result); err != nil {
			return nil, err
		}
		var hasSetjmp bool
		if p.linkedFunctions[SetjmpSymbol] != nil || p.linkedFunctions[SigsetjmpSymbol] != nil || p.linkedFunctions[GetcontextSymbol] != nil || p.linkedFunctions[SwapcontextSymbol] != nil {
			hasSetjmp, err = validateSetjmpContexts(block, params)
			if err != nil {
				return nil, err
			}
		}
		block.Statements = append(paramCleanups, block.Statements...)
		if decl := p.allocaDeclaration(pos); decl != nil {
			block.Statements = append([]*IntStatement{decl}, block.Statements...)
		}
		fn := &IntFunction{GoABI: decl.GoABI, GoABIPos: decl.GoABIPos, FenvAccess: p.fenvAccess, FenvRound: p.fenvRound, HasSetjmp: hasSetjmp, HasCleanup: p.hasCleanup, Name: name, Pos: pos, Variadic: variadic, Result: result, Params: params, Locals: p.locals, VaArgRecords: p.vaArgRecords, Statements: block.Statements}
		if len(fn.Statements) == 1 && fn.Statements[0].Op == "return" {
			fn.Body = fn.Statements[0].Expr
		}
		if fn.GoABI {
			p.planGoABIUnwind(unit, fn) // a go_abi body never registers records (go_abi_unwind.go)
		} else {
			p.planUnwind(unit, fn)
		}
		decl.Definition = fn
		decl.InlineDefinition = !decl.Internal && decl.allFileDeclarationsInline
		decl.inlineViolation = p.inlineAudit
		p.params, p.locals, p.scopes, p.occupiedScopes = nil, nil, nil, nil
		p.tags = p.tags[:len(p.tags)-1]
		p.trimEnumScopes()
	}
	unit.Objects = append(unit.Objects, p.blockObjects...)
	unit.Declarations = append(unit.Declarations, p.blockFunctions...)
	appendReferencedCompoundObjects(unit, p.compoundObjects)
	for _, decl := range unit.Declarations {
		if !decl.Internal && decl.inlineSpecified && decl.Definition == nil {
			return nil, decl.Pos.Errorf("inline function %q must be defined in the same translation unit", decl.Name)
		}
		decl.InlineDefinition = decl.Definition != nil && !decl.Internal && decl.fileDeclarationSeen && decl.allFileDeclarationsInline
		if decl.InlineDefinition && decl.inlineViolation != nil {
			return nil, decl.inlineViolation
		}
	}
	for _, obj := range unit.Objects {
		if obj.Typ.isIncompleteArray() && obj.tentative {
			if obj.Internal {
				return nil, obj.Pos.Errorf("integer function: internal tentative object %q has incomplete type", obj.Name)
			}
			obj.Typ, _ = ArrayOf(*obj.Typ.Elem, 1)
		}
		defined := obj.tentative || hasObjectInitializer(obj)
		if obj.Typ.Size() == 0 && defined {
			return nil, obj.Pos.Errorf("integer function: object %q has incomplete type", obj.Name)
		}
		if err := obj.objectAlignment.validate(obj.Typ, defined, obj.alignedDefinition); err != nil {
			return nil, obj.Pos.Errorf("%q: %v", obj.Name, err)
		}
	}
	// C23 6.9.1 requires definitions within this translation unit for
	// internal references, even when no relocation needs the symbol.
	for _, ref := range p.internalReferences {
		if fn := ref.function; fn != nil && fn.Definition == nil {
			return nil, ref.pos.Errorf("undefined function %q with internal linkage", fn.Name)
		}
		if obj := ref.object; obj != nil && !obj.tentative && !hasObjectInitializer(obj) {
			return nil, ref.pos.Errorf("undefined object %q with internal linkage", obj.Name)
		}
	}
	for _, ref := range p.contextRefs {
		if !p.contextCalled[ref.expr] {
			return nil, ref.pos.Errorf("the address of the built-in %s cannot be taken and it cannot be called through a pointer: the compiler would not know that the call returns twice or leaves the stack (docs/DESIGN-unwind.md 3.3)", ref.name)
		}
	}
	unit.Complete = true
	return unit, nil
}

func WalkUnitExpressions(unit *IntTranslationUnit, visit func(*IntExpression)) {
	var walkStatement func(*IntStatement)
	walkStatement = func(stmt *IntStatement) {
		if stmt == nil {
			return
		}
		for _, bound := range stmt.Bounds {
			WalkOwnExpression(bound.Expr, visit)
		}
		WalkOwnExpression(stmt.Expr, visit)
		WalkOwnExpression(stmt.Update, visit)
		for _, elem := range stmt.ArrayInit {
			WalkOwnExpression(elem.Expr, visit)
		}
		for _, body := range StatementExpressionBodies(stmt) {
			walkStatement(body)
		}
		for _, child := range stmt.Statements {
			walkStatement(child)
		}
		walkStatement(stmt.ThenBranch)
		walkStatement(stmt.ElseBranch)
	}
	for _, obj := range unit.Objects {
		walkObjectExpressions(obj, visit)
	}
	for _, decl := range unit.Declarations {
		if decl.Definition == nil {
			continue
		}
		for _, param := range decl.Definition.Params {
			for _, bound := range param.Bounds {
				WalkExpression(bound.Expr, visit)
			}
		}
		for _, stmt := range decl.Definition.Statements {
			walkStatement(stmt)
		}
	}
}

func walkObjectExpressions(obj *IntObjectDecl, visit func(*IntExpression)) {
	WalkExpression(obj.Initializer, visit)
	for _, elem := range obj.ArrayInit {
		WalkExpression(elem.Expr, visit)
	}
}

// WalkExpression visits an expression and its operands, including the
// expressions inside the body of a statement expression.
func WalkExpression(expr *IntExpression, visit func(*IntExpression)) {
	walkExpression(expr, visit, true)
}

// WalkOwnExpression is WalkExpression without the statements of statement
// expressions: a statement walker uses it for the expressions of one statement
// and visits StatementExpressionBodies itself, so nothing is seen twice.
func WalkOwnExpression(expr *IntExpression, visit func(*IntExpression)) {
	walkExpression(expr, visit, false)
}

// walkExpression is WalkExpression; bodies says whether the statements of a
// statement expression are entered (StatementExpressionBodies leaves them).
func walkExpression(expr *IntExpression, visit func(*IntExpression), bodies bool) {
	if expr == nil {
		return
	}
	visit(expr)
	for _, bound := range expr.Bounds {
		walkExpression(bound.Expr, visit, bodies)
	}
	walkExpression(expr.Left, visit, bodies)
	walkExpression(expr.Right, visit, bodies)
	walkExpression(expr.Otherwise, visit, bodies)
	for _, arg := range expr.Arguments {
		walkExpression(arg, visit, bodies)
	}
	for _, elem := range expr.CompoundInit {
		walkExpression(elem.Expr, visit, bodies)
	}
	if bodies && expr.Body != nil {
		walkBodyExpressions(expr.Body, visit)
	}
}

// paramNames returns the parameter names, or nil when none is named.
func paramNames(params []IntParameter) []string {
	var names []string
	for i, param := range params {
		if param.Name != "" {
			if names == nil {
				names = make([]string, len(params))
			}
			names[i] = params[i].Name
		}
	}
	return names
}

// InlineSpecified reports whether any declaration of the function says inline.
func (d *IntFunctionDecl) InlineSpecified() bool { return d.inlineSpecified }
