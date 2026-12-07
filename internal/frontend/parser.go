package frontend

import "strings"

// Plain char has a distinct C type regardless of its signedness.
var targetChar = TargetInt{Name: "char", Width: 8, Rank: 1}

func TargetPlainChar(target Target) CType {
	typ := targetChar
	typ.Unsigned = target.PlainCharUnsigned
	return typ
}

func targetWideChar(target Target) CType {
	if target.WCharLong {
		return target.Integer(ScalarLong, target.WCharUnsigned)
	}
	return target.Integer(ScalarInt, target.WCharUnsigned)
}

type FenvRounding uint8

const (
	FenvDynamic FenvRounding = iota
	fenvNearest
	FenvDown
	FenvUp
	FenvTowardZero
)

type IntFunction struct {
	FenvRound             FenvRounding
	FenvAccess            bool
	HasSetjmp             bool
	HasCleanup            bool           // Declares an object with a cleanup attribute or a defer statement.
	Unwind                bool           // Registers an unwind record (unwind_scope.go).
	HasTry                bool           // Contains a try frame checkpoint.
	unwindObject          *IntObjectDecl // The name's object when it was made at link time.
	UnwindName            *IntExpression // The function's name as a string, for messages.
	PlainScopes           bool           // No clean-up, defer or try of its own (VLAs only): a longjmp may discard its record.
	Boundary              bool           // May be entered from outside nyancc's chain: reads its return address and pushes a boundary record unless the caller is nyancc code (unit_symbols.go, lower_unwind.go).
	Library               bool           // Defined by a bundled library source (<nyancc/...>), not by the program: not part of the code ranges of the chain.
	ChainCode             bool           // A library function whose code counts as nyancc code in the chain's ranges (the entry of makecontext stacks, library/context.c).
	Persist               bool           // Every local and parameter lives in memory (a defer body runs from the landing pad).
	GoABI                 bool           // [[nyancc::go_abi]]: the body is lowered with the Go ABI (go_abi.go).
	GoABIPos              SourcePosition // Where the attribute was written.
	goABIRaises, goABITry bool           // raise or reraise, try (go_abi_unwind.go)
	GoABICtx              bool           // takes the hidden context parameter: raises, tries, or calls a function that does
	GoABIChain            bool           // calls nyancc C functions that may raise: through the gate
	goABIMayUnwind        bool           // can return with an exception in flight
	GoABIPin              *GoABIPin      // Why the body pins its OS thread, decided at link time (go_abi_pin.go).
	BluntMemory           bool           // Keep every local and parameter of a returns-twice function in memory (setjmp_memory.go).
	Name                  string
	Pos                   SourcePosition // Where the definition is declared, for diagnostics about the emitted code.
	Variadic              bool
	Result                TargetInt
	Params                []IntParameter
	Locals                []IntLocal
	VaArgRecords          []*CRecord
	Body                  *IntExpression
	Statements            []*IntStatement
}

type IntLocal struct {
	Alignment   int
	constant    *constexprValue
	Name        string
	Typ         TargetInt
	Addressable bool
	register    bool
	AllocaList  bool // The hidden head of the function's alloca blocks (alloca.go).
	// scopeEnd is len(locals) when the enclosing block closed: locals from
	// that index on are declared after this one is out of scope. Zero means
	// the local lives to the end of the function.
	ScopeEnd int
}

type IntParameter struct {
	Alignment       int
	Bounds          []*CArrayBound
	Name            string
	Typ             TargetInt
	registerAddress *SourcePosition // non-nil for register, zero until its address is used
	// cleanup is the parameter's cleanup attribute. It takes effect when the
	// declaration is a function definition (docs/DESIGN-unwind.md 2.1).
	cleanup *cAttribute
}

type IntExpression struct {
	DirectCall      bool // Callee is a bare function identifier.
	fenvRound       FenvRounding
	alignment       int
	Bounds          []*CArrayBound
	constant        *constexprValue
	register        bool
	registerAddress *SourcePosition
	Op              string
	Operation       string
	CalcType        CType
	Typ             TargetInt
	Literal         uint64
	LongDouble      [2]uint64
	Parameter       int
	Local           int
	Left, Right     *IntExpression
	Otherwise       *IntExpression
	Callee          *IntFunctionDecl
	Object          *IntObjectDecl
	Member          *CMember
	Arguments       []*IntExpression
	Site            *CallSite // Where a call was written (calls only).
	StringUnits     []uint64
	CompoundInit    []CInitElement
	Body            *IntStatement // stmt_expr: the statements before the value (stmt_expr.go)
}

type contextReference struct {
	expr *IntExpression
	pos  SourcePosition
	name string
}

type gotoReference struct {
	name    string
	pos     SourcePosition
	vmScope map[int]string
}

type internalReference struct {
	function *IntFunctionDecl
	object   *IntObjectDecl
	pos      SourcePosition
}

type intParser struct {
	gnu                  bool // GNU extensions on (SourceOptions.GNU)
	advisor              *attributeAdvisor
	hosted               bool
	fenvRound            FenvRounding // Implementation default is dynamic rounding.
	fenvAccess           bool         // Implementation default and DEFAULT are off.
	currentFunctionName  string
	functionNameObject   *IntObjectDecl
	inlineAudit          error
	internalReferences   []internalReference
	declaratorAttributes []cAttribute
	// Set by a declaration that supports the cleanup attribute for the next
	// declarator (acceptCleanup) and specifier list (specifierCleanupOK); the
	// attributes found come back in declaratorAttributes and specifierCleanups.
	acceptCleanup             bool
	declaratorAllowCleanup    bool
	specifierCleanupOK        bool
	specifierCleanups         []cAttribute
	autoCleanups              []cAttribute
	autoDeclCleanups          []cAttribute
	autoCleanupOK             bool
	inDefer                   int  // Depth of enclosing defer statements.
	hasCleanup                bool // The function being parsed declared a cleanup object.
	allocaListLocal           int  // 1 + the index of the alloca list local of the function being parsed, 0 for none.
	arrayBoundExpressionDepth int
	depth                     int // Current recursion depth; see enter.
	pendingArrayBounds        []*CArrayBound
	initializingName          string
	target                    Target
	enumLog                   []Enumerator // File-scope enumerators in declaration order.
	typedefPos                map[string]SourcePosition
	typedefOf                 map[string]string
	check                     checkpoint
	inVariadicFunction        bool
	prototypeDepth            int
	prototypeOuterParams      [][]IntParameter
	prototypeEnclosingParams  []IntParameter
	vaListType                CType
	vaArgRecords              []*CRecord

	tokens          []PpToken
	at              int
	params          []IntParameter
	locals          []IntLocal
	scopes          []map[string]int
	occupiedScopes  []int // Indices of enclosing scopes (not the innermost) that declare something.
	linkedScopes    []map[string]*IntExpression
	blockObjects    []*IntObjectDecl
	blockFunctions  []*IntFunctionDecl
	linkedObjects   map[string]*IntObjectDecl
	linkedFunctions map[string]*IntFunctionDecl
	// contextRefs: uses of the context built-ins by name, and which of them
	// are the callee of a direct call; the rest take the address of a
	// built-in, which is an error (docs/DESIGN-unwind.md 3.3).
	contextRefs     []contextReference
	contextCalled   map[*IntExpression]bool
	typedefs        []map[string]CType
	fileTypedefs    map[string]CType
	tags            []map[string]*CRecord
	enumScopes      []map[string]*enumConstant
	loopDepth       int
	switchLabels    []*switchLabels
	labels          map[string]SourcePosition
	gotos           []gotoReference
	vmIdentifiers   []vmIdentifier
	vmNextID        int
	vmLabelScopes   map[string]map[int]string
	eof             SourcePosition
	functions       map[string]*IntFunctionDecl
	objects         map[string]*IntObjectDecl
	compoundObjects []*IntObjectDecl
}

func ParseIntFunction(tokens []PpToken) (*IntFunction, error) {
	return SingleIntFunction(ParseIntTranslationUnit(tokens))
}

func SingleIntFunction(unit *IntTranslationUnit, err error) (*IntFunction, error) {
	if err != nil {
		return nil, err
	}
	if len(unit.Objects) != 0 || len(unit.Declarations) != 1 || unit.Declarations[0].Definition == nil {
		return nil, SourcePosition{}.Errorf("integer function: expected exactly one function definition")
	}
	return unit.Declarations[0].Definition, nil
}

// typedefType resolves the ordinary identifier namespace from inner to outer scope.
func (p *intParser) typedefType(name string) (CType, bool) {
	if name == p.initializingName {
		return CType{}, false
	}
	if p.prototypeDepth > 0 {
		if _, found := p.prototypeIdentifier(name); found {
			return CType{}, false
		}
	}
	for i := len(p.scopes) - 1; i >= 0; i = p.nextScope(i) {
		if _, ok := p.scopes[i][name]; ok {
			return CType{}, false
		}
		if _, ok := p.linkedScopes[i][name]; ok {
			return CType{}, false
		}
		if p.enumAtScope(i+2, name) != nil {
			return CType{}, false
		}
		if typ, ok := p.typedefs[i][name]; ok {
			return typ, true
		}
	}
	params := p.params
	if p.prototypeDepth > 0 {
		params = p.prototypeEnclosingParams
	}
	for _, param := range params {
		if param.Name == name {
			return CType{}, false
		}
	}
	if p.enumAtScope(0, name) != nil {
		return CType{}, false
	}
	typ, ok := p.fileTypedefs[name]
	return typ, ok
}

// prototypeIdentifier searches each nested prototype scope from inside out.
func (p *intParser) prototypeIdentifier(name string) (*IntExpression, bool) {
	for level := p.prototypeDepth - 1; level >= 0; level-- {
		if e := p.enumAtScope(len(p.tags)-p.prototypeDepth+level, name); e != nil {
			return e.expression(), true
		}
		params := p.params
		if level < p.prototypeDepth-1 {
			params = p.prototypeOuterParams[level]
		}
		for i, param := range params {
			if param.Name == name {
				return &IntExpression{Op: "parameter", Typ: param.Typ, Parameter: i, registerAddress: param.registerAddress}, true
			}
		}
	}
	return nil, false
}

func (p *intParser) startsDeclaration() bool {
	if p.startsAttribute() || p.peek() == "inline" || p.peek() == "_Noreturn" || p.peek() == "typedef" || p.peek() == "auto" || p.peek() == "register" || p.peek() == "static" || p.peek() == "extern" || p.peek() == "constexpr" || p.peek() == "thread_local" || p.peek() == "_Thread_local" || p.peek() == "alignas" || p.peek() == "_Alignas" || isCTypeStart(p.peek()) {
		return true
	}
	_, ok := p.typedefType(p.peek())
	return ok
}

// Attributes may precede a declaration, statement, or an attribute
// declaration. Look past them before choosing the block-item grammar.
func (p *intParser) startsBlockDeclaration() bool {
	if !p.startsAttribute() {
		return p.startsDeclaration()
	}
	save := p.at
	_, err := p.attributeSpecifiers()
	declaration := err == nil && (p.peek() == ";" || p.startsDeclaration())
	p.at = save
	return declaration
}

func (p *intParser) peek() string {
	if p.at == len(p.tokens) {
		return ""
	}
	return p.tokens[p.at].Text
}

func (p *intParser) Position() SourcePosition {
	if p.at < len(p.tokens) {
		return p.tokens[p.at].Pos
	}
	return p.eof
}

// maxParseDepth bounds the recursion of the parser, which would otherwise
// overflow the Go stack (a fatal error that cannot be recovered) on input such
// as a hundred thousand open parentheses. It is far above the translation
// limits of N3220 5.2.5.2.
const maxParseDepth = 10000

// enter counts one level of recursion; the caller defers leave on success.
func (p *intParser) enter() error {
	p.check.tick()
	if p.depth >= maxParseDepth {
		return p.Errorf("nesting is too deep (more than %d levels)", maxParseDepth)
	}
	p.depth++
	return nil
}

func (p *intParser) leave() { p.depth-- }

func (p *intParser) Errorf(format string, args ...any) error {
	return p.Position().Errorf("integer function: "+format, args...)
}

func (p *intParser) expect(s string) error {
	if p.peek() != s {
		return p.Errorf("expected %q, got %q", s, p.peek())
	}
	p.at++
	return nil
}

func (p *intParser) identifier() (string, error) {
	if p.at == len(p.tokens) || p.tokens[p.at].Kind != ppIdentifier || isCKeyword(p.peek()) {
		return "", p.Errorf("expected identifier, got %q", p.peek())
	}
	s := p.peek()
	p.at++
	return s, nil
}

func isCKeyword(s string) bool {
	switch s {
	case "auto", "break", "case", "char", "const", "continue", "default", "do", "double", "else", "enum", "extern", "float", "for", "goto", "if", "inline", "int", "long", "register", "restrict", "return", "short", "signed", "sizeof", "static", "struct", "switch", "typedef", "union", "unsigned", "void", "volatile", "while", "_Alignas", "_Alignof", "_Atomic", "_BitInt", "_Bool", "_Complex", "_Decimal32", "_Decimal64", "_Decimal128", "_Generic", "_Imaginary", "_Noreturn", "_Static_assert", "_Thread_local", "alignas", "alignof", "bool", "constexpr", "false", "nullptr", "static_assert", "thread_local", "true", "typeof", "typeof_unqual":
		return true
	}
	return false
}

func (p *intParser) integerType() (TargetInt, error) {
	start := p.Position()
	counts := map[string]int{}
	for {
		s := p.peek()
		switch s {
		case "signed", "unsigned", "char", "short", "int", "long":
			counts[s]++
			p.at++
		default:
			goto done
		}
	}
done:
	if len(counts) == 0 {
		return TargetInt{}, start.Errorf("integer function: expected a type specifier")
	}
	if counts["signed"] > 1 || counts["unsigned"] > 1 ||
		(counts["signed"] > 0 && counts["unsigned"] > 0) ||
		counts["char"] > 1 || counts["short"] > 1 || counts["int"] > 1 || counts["long"] > 2 ||
		(counts["char"] > 0 && (counts["short"] > 0 || counts["int"] > 0 || counts["long"] > 0)) ||
		(counts["short"] > 0 && counts["long"] > 0) {
		return TargetInt{}, start.Errorf("integer function: invalid combination of type specifiers")
	}
	u := counts["unsigned"] != 0
	switch {
	case counts["char"] != 0:
		if u {
			return targetUChar, nil
		}
		if counts["signed"] != 0 {
			return targetSChar, nil
		}
		return TargetPlainChar(p.target), nil
	case counts["short"] != 0:
		if u {
			return TargetUShort, nil
		}
		return targetShort, nil
	case counts["long"] == 1:
		return p.target.Integer(ScalarLong, u), nil
	case counts["long"] == 2:
		return p.target.Integer(ScalarLongLong, u), nil
	default:
		if u {
			return TargetUInt, nil
		}
		return TargetIntType, nil
	}
}

func intPrecedence(op string) int {
	switch op {
	case "||":
		return 2
	case "&&":
		return 3
	case "|":
		return 4
	case "^":
		return 5
	case "&":
		return 6
	case "==", "!=":
		return 7
	case "<", "<=", ">", ">=":
		return 8
	case "<<", ">>":
		return 9
	case "+", "-":
		return 10
	case "*", "/", "%":
		return 11
	}
	return 0
}

func (p *intParser) primary() (*IntExpression, error) {
	if p.peek() == "_Generic" {
		return p.genericSelection()
	}
	if p.startsStatementExpression() {
		return p.statementExpression()
	}
	if p.peek() == "(" {
		p.at++
		expr, err := p.fullExpression()
		if err != nil {
			return nil, err
		}
		if err = p.expect(")"); err != nil {
			return nil, err
		}
		return expr, nil
	}

	if p.at == len(p.tokens) {
		return nil, p.Errorf("expected expression")
	}
	t := p.tokens[p.at]
	p.at++
	if t.Kind == ppIdentifier && t.Text == "nullptr" {
		return &IntExpression{Op: "literal", Typ: p.target.Nullptr()}, nil
	}
	if t.Kind == ppIdentifier && (t.Text == "true" || t.Text == "false") {
		value := uint64(0)
		if t.Text == "true" {
			value = 1
		}
		return &IntExpression{Op: "literal", Typ: TargetBool, Literal: value}, nil
	}
	if t.Kind == ppString {
		start := p.at - 1
		for p.at < len(p.tokens) && p.tokens[p.at].Kind == ppString {
			p.at++
		}
		elem, units, err := decodeCStringLiterals(p.tokens[start:p.at], p.target)
		if err != nil {
			return nil, err
		}
		typ, err := ArrayOf(elem, len(units))
		if err != nil {
			return nil, err
		}
		return &IntExpression{Op: "string", Typ: typ, StringUnits: units}, nil
	}
	if t.Kind == PpNumber {
		if isFloatLiteralSpelling(t.Text) {
			if strings.HasSuffix(t.Text, "L") || strings.HasSuffix(t.Text, "l") {
				bits, err := ParseLongDoubleLiteral(t, p.target, p.fenvRound)
				if err != nil {
					return nil, err
				}
				return &IntExpression{Op: "long_double", Typ: LongDoubleType(p.target), LongDouble: bits}, nil
			}
			value, typ, err := ParseFloatLiteral(t, p.fenvRound)
			if err != nil {
				return nil, err
			}
			if isDouble(typ) {
				typ = p.target.Double()
			}
			return &IntExpression{Op: "float", Typ: typ, Literal: value}, nil
		}
		value, typ, err := parseIntLiteral(t, p.target)
		if err != nil {
			return nil, err
		}
		return &IntExpression{Op: "literal", Typ: typ, Literal: value}, nil
	}
	if t.Kind == ppCharacter {
		value, typ, err := parseCharacterConstant(t, p.target)
		if err != nil {
			return nil, err
		}
		return &IntExpression{Op: "literal", Typ: typ, Literal: value}, nil
	}
	if t.Kind == ppIdentifier && !isCKeyword(t.Text) {
		if args, ok := p.allocaBuiltinKind(t.Text); ok {
			return p.allocaCall(t.Text, args, t.Pos)
		}
		if t.Text == p.initializingName {
			return nil, t.Pos.Errorf("identifier %q is not visible in its initializer", t.Text)
		}
		if p.prototypeDepth > 0 {
			if expr, found := p.prototypeIdentifier(t.Text); found {
				return expr, nil
			}
		}
		for i := len(p.scopes) - 1; i >= 0; i = p.nextScope(i) {
			if local, ok := p.scopes[i][t.Text]; ok {
				p.useLocal(local, t.Text, t.Pos)
				return &IntExpression{Op: "local", Typ: p.locals[local].Typ, Local: local, constant: p.locals[local].constant}, nil
			}
			if binding, ok := p.linkedScopes[i][t.Text]; ok {
				p.recordInternalReference(binding, t.Pos, t.Text)
				p.useBinding(binding, t.Text, t.Pos)
				return binding, nil
			}
			if e := p.enumAtScope(i+2, t.Text); e != nil {
				p.useEnumerator(e, t.Text, t.Pos)
				return e.expression(), nil
			}
			if _, ok := p.typedefs[i][t.Text]; ok {
				return nil, t.Pos.Errorf("typedef name %q is not an expression", t.Text)
			}
		}
		params := p.params
		if p.prototypeDepth > 0 {
			params = p.prototypeEnclosingParams
		}
		for i, param := range params {
			if param.Name == t.Text {
				return &IntExpression{Op: "parameter", Typ: param.Typ, Parameter: i, register: param.registerAddress != nil}, nil
			}
		}
		if t.Text == "__func__" && p.currentFunctionName != "" {
			return p.predefinedFunctionName(t.Pos)
		}
		if _, ok := p.typedefType(t.Text); ok {
			return nil, t.Pos.Errorf("integer function: typedef name %q is not an expression", t.Text)
		}
		if e := p.enumAtScope(0, t.Text); e != nil {
			p.useEnumerator(e, t.Text, t.Pos)
			return e.expression(), nil
		}
		if obj, ok := p.objects[t.Text]; ok {
			binding := &IntExpression{Op: "object", Typ: obj.Typ, Object: obj}
			p.recordInternalReference(binding, t.Pos, t.Text)
			p.useBinding(binding, t.Text, t.Pos)
			return binding, nil
		}
		if decl, ok := p.functions[t.Text]; ok {
			if t.Text == "alloca" && p.gnu && decl.Definition == nil && !decl.Internal {
				return p.allocaCall(t.Text, 1, t.Pos)
			}
			binding := &IntExpression{Op: "function", Typ: DeclarationFunctionType(decl), Callee: decl}
			if IsContextBuiltinName(decl.Name) && !decl.Internal && decl.Definition == nil {
				p.contextRefs = append(p.contextRefs, contextReference{binding, t.Pos, decl.Name})
			}
			p.recordInternalReference(binding, t.Pos, t.Text)
			p.useBinding(binding, t.Text, t.Pos)
			return binding, nil
		}
		if t.Text == "__nyancc_try_frame" {
			return nil, t.Pos.Errorf("catch or reraise outside a try statement (<stdunwind.h>)")
		}
		return nil, t.Pos.Errorf("integer function: unknown identifier %q", t.Text)
	}
	return nil, t.Pos.Errorf("integer function: expected an expression, got %q", t.Text)
}

// Record references before folding or initializer overrides can discard them.
// The inline constraint applies even inside unevaluated expressions.
func (p *intParser) recordInternalReference(expr *IntExpression, pos SourcePosition, name string) {
	internalObject := expr.Object != nil && expr.Object.Internal && !strings.HasPrefix(expr.Object.Name, "$block.")
	if !internalObject && (expr.Callee == nil || !expr.Callee.Internal) {
		return
	}
	p.internalReferences = append(p.internalReferences, internalReference{function: expr.Callee, object: expr.Object, pos: pos})
	if p.inlineAudit == nil {
		p.inlineAudit = pos.Errorf("inline definition references identifier %q with internal linkage", name)
	}
}
func (p *intParser) auditInlineStatic(typ CType, pos SourcePosition) {
	if p.inlineAudit == nil && typ.Qualifiers()&CConst == 0 {
		p.inlineAudit = pos.Errorf("inline definition contains a modifiable object with static storage duration")
	}
}

// Function specifiers are forbidden on declarations of hosted main, including
// declarations that occur before the definition or inside another function.
func (p *intParser) checkHostedMainSpecifier(name string, pos SourcePosition, specifiers cStorage) error {
	if p.hosted && name == "main" && (specifiers.inline || specifiers.noReturnSpecifier) {
		return pos.Errorf("hosted main declaration cannot have a function specifier")
	}
	return nil
}
