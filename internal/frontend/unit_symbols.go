package frontend

import (
	"fmt"
	"strings"
)

// LinkedIntProgram assigns a unique symbol to each declaration and collects
// the definitions to compile. Only external definitions are exported.
type LinkedIntProgram struct {
	Hosted bool
	// Target is the first unit's.
	Target               Target
	Functions            []LinkedIntFunction
	Targets              map[*IntFunctionDecl]string
	Exports              map[string]string
	GoExports            map[string]bool
	GoPackedEntries      map[string]string
	Objects              []LinkedIntObject
	ObjectTargets        map[*IntObjectDecl]string
	ExternalFunctions    map[string]uintptr
	ExternalObjects      map[string]uintptr
	ExternalThreadLocals map[string]uintptr
	UndefinedFunctions   map[string]bool
	GoXcall              bool                  // the gate between go_abi functions and raising C code is linked (go_abi_unwind.go)
	goCallouts           map[string]*GoCallout // by symbol: Go functions that go_abi bodies call
	// usesUnwind: the program registers scopes or raises, so the unwind
	// library is linked and its functions are part of the chain.
	UsesUnwind bool
	// chainSection: object output puts the program's function bodies in the
	// section nyancc_text (set by the object emitters).
	ChainSection bool
}

type LinkedIntObject struct {
	Symbol      string
	Declaration *IntObjectDecl
}

type intLinkObject struct {
	objectAlignment
	declaration *IntObjectDecl
	definition  *IntObjectDecl
	symbol      string
	typ         CType
}

func (sym *intLinkObject) validateNativeAddress(address uintptr) error {
	name := sym.declaration.Name
	if err := sym.objectAlignment.validate(sym.typ, false, false); err != nil {
		return sym.declaration.Pos.Errorf("%q: %v", name, err)
	}
	if sym.objectAlignment.Specified() && address&uintptr(max(sym.Alignment, sym.typ.Align(), 1)-1) != 0 {
		return sym.declaration.Pos.Errorf("native address for %q does not meet its declared alignment", name)
	}
	return nil
}

type LinkedIntFunction struct {
	Symbol     string
	Definition *IntFunction
}

type intLinkSymbol struct {
	declaration *IntFunctionDecl
	definition  *IntFunctionDecl
	symbol      string
	typ         CType
	goEntry     bool
	goABI       *IntFunctionDecl // the first declaration with [[nyancc::go_abi]]
}

// LinkIntTranslationUnits resolves declarations according to their linkage.
// '$' cannot begin a C identifier, keeping internal symbols distinct from
// external symbols and from internal symbols in other translation units.
func LinkIntTranslationUnits(units []*IntTranslationUnit) (*LinkedIntProgram, error) {
	return linkIntTranslationUnitsWithSymbols(units, NativeSymbols{})
}

// linkIntTranslationUnitsWithSymbols resolves matching external declarations to
// explicit native addresses. Extra entries are allowed but are not forwarded.
func linkIntTranslationUnitsWithSymbols(units []*IntTranslationUnit, natives NativeSymbols) (*LinkedIntProgram, error) {
	return LinkIntTranslationUnitsWithResolver(units, natives, nil, nil)
}

func LinkIntTranslationUnitsWithResolver(
	units []*IntTranslationUnit, natives NativeSymbols,
	resolve func(*IntFunctionDecl) (uintptr, error),
	resolveObject func(*IntObjectDecl) (uintptr, error),
) (*LinkedIntProgram, error) {
	return CollectIntSymbols(units, natives, resolve, resolveObject, false)
}

// CollectIntSymbols can preserve undefined external references for the system
// linker. Internal definitions are still required in the translation unit.
func CollectIntSymbols(
	units []*IntTranslationUnit, natives NativeSymbols,
	resolve func(*IntFunctionDecl) (uintptr, error),
	resolveObject func(*IntObjectDecl) (uintptr, error),
	allowUndefined bool,
) (*LinkedIntProgram, error) {
	return CollectIntSymbolsEntries(units, natives, resolve, resolveObject, allowUndefined, true)
}

// CollectIntSymbolsEntries is collectIntSymbols with a choice of what makes a
// function an entry from outside the chain: with exportedEntries, every
// external definition; without it only functions whose address is taken and
// extern "Go" entries (the outputs whose unwind library cannot tell a nyancc
// caller from another, where an exported function that nyancc calls directly
// would otherwise be a boundary).
func CollectIntSymbolsEntries(
	units []*IntTranslationUnit, natives NativeSymbols,
	resolve func(*IntFunctionDecl) (uintptr, error),
	resolveObject func(*IntObjectDecl) (uintptr, error),
	allowUndefined, exportedEntries bool,
) (*LinkedIntProgram, error) {
	for name, address := range natives.Functions {
		if address == 0 {
			return nil, fmt.Errorf("native function %q has zero address", name)
		}
		if _, ok := natives.Objects[name]; ok {
			return nil, fmt.Errorf("native symbol %q declared as both object and function", name)
		}
	}
	for name, address := range natives.Objects {
		if address == 0 {
			return nil, fmt.Errorf("native object %q has zero address", name)
		}
	}
	program := &LinkedIntProgram{Targets: make(map[*IntFunctionDecl]string), Exports: make(map[string]string), ObjectTargets: make(map[*IntObjectDecl]string), ExternalFunctions: make(map[string]uintptr), ExternalObjects: make(map[string]uintptr), ExternalThreadLocals: make(map[string]uintptr)}
	if len(units) > 0 {
		program.Target = units[0].Target
	}
	if allowUndefined {
		program.UndefinedFunctions = make(map[string]bool)
	}
	external := make(map[string]*intLinkSymbol)
	externalObjects := make(map[string]*intLinkObject)
	var definitions []*intLinkSymbol
	var inlineDefinitions []*IntFunction
	var objectDefinitions []*intLinkObject
	for unitIndex, unit := range units {
		internal := make(map[string]*intLinkSymbol)
		internalObjects := make(map[string]*intLinkObject)
		for _, decl := range unit.Declarations {
			table := external
			objects := externalObjects
			if decl.Internal {
				table = internal
				objects = internalObjects
			}
			if objects[decl.Name] != nil {
				return nil, decl.Pos.Errorf("%q declared as both object and function", decl.Name)
			}
			typ := DeclarationFunctionType(decl)
			sym := table[decl.Name]
			if sym == nil {
				name := decl.Name
				if decl.Internal {
					name = fmt.Sprintf("$%d$%s", unitIndex, decl.Name)
				}
				sym = &intLinkSymbol{declaration: decl, symbol: name, typ: typ}
				table[decl.Name] = sym
			} else if !CompatibleExternalCType(sym.typ, typ) {
				return nil, decl.Pos.Errorf("conflicting types for function %q", decl.Name)
			} else {
				sym.typ = compositeCType(sym.typ, typ)
			}
			program.Targets[decl] = sym.symbol
			sym.goEntry = sym.goEntry || decl.GoEntry
			if err := sym.noteGoABI(decl); err != nil {
				return nil, err
			}
			if decl.Definition != nil {
				if decl.InlineDefinition {
					// C permits each call to use the external definition. An
					// inline definition still contributes referenced symbols.
					inlineDefinitions = append(inlineDefinitions, decl.Definition)
					continue
				}
				if sym.definition != nil {
					return nil, decl.Pos.Errorf("duplicate definition of function %q", decl.Name)
				}
				sym.definition = decl
				definitions = append(definitions, sym)
				if !decl.Internal {
					program.Exports[decl.Name] = sym.symbol
				}
			}
		}
		// A translation unit's tentative declarations form one definition,
		// unless an initialized definition in that unit supersedes them.
		unitObjects := make(map[*intLinkObject]*IntObjectDecl)
		var unitOrder []*intLinkObject
		for _, decl := range unit.Objects {
			table := externalObjects
			functions := external
			if decl.Internal {
				table = internalObjects
				functions = internal
			}
			if functions[decl.Name] != nil {
				return nil, decl.Pos.Errorf("%q declared as both object and function", decl.Name)
			}
			sym := table[decl.Name]
			if sym == nil {
				name := decl.Name
				if decl.Internal {
					name = fmt.Sprintf("$%d$%s", unitIndex, decl.Name)
				}
				sym = &intLinkObject{declaration: decl, symbol: name, typ: decl.Typ}
				table[decl.Name] = sym
			} else if sym.declaration.ThreadLocal != decl.ThreadLocal {
				return nil, decl.Pos.Errorf("conflicting storage durations for object %q", decl.Name)
			} else if !CompatibleExternalCType(sym.typ, decl.Typ) {
				return nil, decl.Pos.Errorf("conflicting types for object %q", decl.Name)
			} else {
				sym.typ = compositeCType(sym.typ, decl.Typ)
			}
			if err := sym.objectAlignment.merge(decl.objectAlignment); err != nil {
				return nil, decl.Pos.Errorf("%q: %v", decl.Name, err)
			}
			program.ObjectTargets[decl] = sym.symbol
			if hasObjectInitializer(decl) || decl.tentative {
				prior := unitObjects[sym]
				if prior == nil {
					unitOrder = append(unitOrder, sym)
					unitObjects[sym] = decl
				} else if hasObjectInitializer(decl) {
					if hasObjectInitializer(prior) {
						return nil, decl.Pos.Errorf("duplicate definition of object %q", decl.Name)
					}
					unitObjects[sym] = decl
				}
			}
		}
		for _, sym := range unitOrder {
			decl := unitObjects[sym]
			if sym.definition != nil {
				return nil, decl.Pos.Errorf("duplicate definition of object %q", decl.Name)
			}
			sym.definition = decl
			objectDefinitions = append(objectDefinitions, sym)
		}
	}
	for name, sym := range external {
		if _, ok := natives.Objects[name]; ok {
			return nil, sym.declaration.Pos.Errorf("%q declared as both object and function", name)
		}
		if address, ok := natives.Functions[name]; ok {
			if sym.definition != nil {
				return nil, sym.definition.Pos.Errorf("duplicate definition of function %q", name)
			}
			program.ExternalFunctions[sym.symbol] = address
		}
	}
	for name, sym := range externalObjects {
		if _, ok := natives.Functions[name]; ok && !sym.declaration.ThreadLocal {
			return nil, sym.declaration.Pos.Errorf("%q declared as both object and function", name)
		}
		if address, ok := natives.Objects[name]; ok {
			if sym.declaration.ThreadLocal {
				return nil, sym.declaration.Pos.Errorf("native object %q has conflicting storage duration", name)
			}
			if sym.definition != nil {
				return nil, sym.definition.Pos.Errorf("duplicate definition of object %q", name)
			}
			if err := sym.validateNativeAddress(address); err != nil {
				return nil, err
			}
			program.ExternalObjects[sym.symbol] = address
		}
		if address, ok := natives.Functions[name]; ok && sym.declaration.ThreadLocal {
			if sym.definition != nil {
				return nil, sym.definition.Pos.Errorf("duplicate definition of object %q", name)
			}
			if err := sym.objectAlignment.validate(sym.typ, false, false); err != nil {
				return nil, sym.declaration.Pos.Errorf("%q: %v", name, err)
			}
			program.ExternalThreadLocals[sym.symbol] = address
		}
	}
	for _, sym := range external {
		if sym.goABI != nil && sym.definition == nil {
			return nil, sym.goABI.Pos.Errorf("go_abi function %q is not defined in the program: a Go-ABI function has no C-ABI body to resolve to a native address", sym.goABI.Name)
		}
	}
	definitions = pruneUnreferencedInlineStatics(program, definitions, inlineDefinitions, objectDefinitions)
	defined := make(map[string]bool, len(definitions))
	for _, sym := range definitions {
		defined[sym.symbol] = true
		if sym.goABI != nil && !sym.definition.Internal {
			sym.goEntry = true // callable from Go like an extern "Go" definition
		}
		program.Functions = append(program.Functions, LinkedIntFunction{Symbol: sym.symbol, Definition: sym.definition.Definition})
		if sym.goEntry {
			if program.GoExports == nil {
				program.GoExports = make(map[string]bool)
			}
			program.GoExports[sym.definition.Name] = true
		}
	}
	objectDefined := make(map[string]bool, len(objectDefinitions))
	for _, sym := range objectDefinitions {
		if err := sym.objectAlignment.validate(sym.typ, true, sym.definition.alignedDefinition); err != nil {
			return nil, sym.definition.Pos.Errorf("%q: %v", sym.definition.Name, err)
		}
		objectDefined[sym.symbol] = true
		program.Objects = append(program.Objects, LinkedIntObject{Symbol: sym.symbol, Declaration: sym.definition})
	}
	// A function used as a value (not as the callee of a direct call) has
	// its address taken. When the program uses unwinding, such a function may
	// be entered from native code, so its prologue reads the return address and
	// pushes a boundary record unless the caller is nyancc code
	// (docs/DESIGN-unwind.md, "Chain design", "Boundaries").
	addressTaken := make(map[string]bool)
	directCallees := make(map[*IntExpression]bool)
	usesUnwind := false
	var visitStmt func(*IntStatement) error
	var visitExpr func(*IntExpression) error
	visitExpr = func(expr *IntExpression) error {
		if expr == nil {
			return nil
		}
		if expr.Op == "call" && expr.DirectCall && expr.Left != nil {
			directCallees[expr.Left] = true
		}
		if expr.Op == "function" && expr.Callee != nil && !directCallees[expr] {
			if target, ok := program.Targets[expr.Callee]; ok {
				addressTaken[target] = true
			}
		}
		if expr.Op == "call" && expr.Callee != nil && IsUnwindRuntimeName(expr.Callee.Name) {
			usesUnwind = true
		}
		for _, bound := range expr.Bounds {
			if err := visitExpr(bound.Expr); err != nil {
				return err
			}
		}
		if expr.Op == "function" || expr.Op == "call" && expr.Callee != nil {
			target, ok := program.Targets[expr.Callee]
			if expr.Op == "call" && IsJumpIntrinsic(expr.Callee) {
				// A built-in has no symbol. Recording it as undefined only
				// selects the library that defines its helpers.
				if allowUndefined && ok {
					program.UndefinedFunctions[target] = true
				}
			} else if !ok || (!defined[target] && program.ExternalFunctions[target] == 0) {
				if expr.Callee == nil {
					return fmt.Errorf("call has no function declaration")
				}
				if ok && !allowUndefined && resolve != nil && !expr.Callee.Internal && isGoCalloutDecl(external, expr.Callee) {
					known := program.goCallouts[target] != nil
					callout, err := program.resolveGoCallout(expr.Callee, target, natives)
					if err != nil {
						return err
					}
					for decl, symbol := range program.Targets {
						if !known && symbol == target {
							decl.GoCallout = callout
						}
					}
				} else if ok && allowUndefined && !expr.Callee.Internal {
					program.UndefinedFunctions[target] = true
				} else if ok && resolve != nil && !expr.Callee.Internal {
					address, err := resolve(expr.Callee)
					if err != nil {
						return expr.Callee.Pos.Errorf("resolve %q: %v", expr.Callee.Name, err)
					}
					if address == 0 {
						return expr.Callee.Pos.Errorf("undefined function %q", expr.Callee.Name)
					}
					program.ExternalFunctions[target] = address
				} else {
					return expr.Callee.Pos.Errorf("undefined function %q", expr.Callee.Name)
				}
			}
		}
		if expr.Op == "object" {
			target, ok := program.ObjectTargets[expr.Object]
			if !ok || (!objectDefined[target] && program.ExternalObjects[target] == 0 && program.ExternalThreadLocals[target] == 0 && !(allowUndefined && !expr.Object.Internal)) {
				if expr.Object == nil {
					return fmt.Errorf("object reference has no declaration")
				}
				var address uintptr
				if ok && resolveObject != nil && !expr.Object.Internal && !expr.Object.ThreadLocal {
					var err error
					address, err = resolveObject(expr.Object)
					if err != nil {
						return expr.Object.Pos.Errorf("resolve %q: %v", expr.Object.Name, err)
					}
				}
				if address == 0 {
					return expr.Object.Pos.Errorf("undefined object %q", expr.Object.Name)
				}
				if err := externalObjects[expr.Object.Name].validateNativeAddress(address); err != nil {
					return err
				}
				program.ExternalObjects[target] = address
			}
		}
		for _, child := range []*IntExpression{expr.Left, expr.Right, expr.Otherwise} {
			if err := visitExpr(child); err != nil {
				return err
			}
		}
		for _, arg := range expr.Arguments {
			if err := visitExpr(arg); err != nil {
				return err
			}
		}
		for _, elem := range expr.CompoundInit {
			if err := visitExpr(elem.Expr); err != nil {
				return err
			}
		}
		return visitStmt(expr.Body)
	}
	visitStmt = func(stmt *IntStatement) error {
		if stmt == nil {
			return nil
		}
		for _, bound := range stmt.Bounds {
			if err := visitExpr(bound.Expr); err != nil {
				return err
			}
		}
		if err := visitExpr(stmt.Expr); err != nil {
			return err
		}
		if err := visitExpr(stmt.Update); err != nil {
			return err
		}
		for _, elem := range stmt.ArrayInit {
			if err := visitExpr(elem.Expr); err != nil {
				return err
			}
		}
		for _, child := range stmt.Statements {
			if err := visitStmt(child); err != nil {
				return err
			}
		}
		if err := visitStmt(stmt.ThenBranch); err != nil {
			return err
		}
		return visitStmt(stmt.ElseBranch)
	}
	visitFunction := func(fn *IntFunction) error {
		for _, param := range fn.Params {
			for _, bound := range param.Bounds {
				if err := visitExpr(bound.Expr); err != nil {
					return err
				}
			}
		}
		if err := visitExpr(fn.Body); err != nil {
			return err
		}
		for _, stmt := range fn.Statements {
			if err := visitStmt(stmt); err != nil {
				return err
			}
		}
		return nil
	}
	for _, sym := range definitions {
		if err := visitFunction(sym.definition.Definition); err != nil {
			return nil, err
		}
	}
	for _, fn := range inlineDefinitions {
		if err := visitFunction(fn); err != nil {
			return nil, err
		}
	}
	for _, sym := range objectDefinitions {
		if err := visitExpr(sym.definition.Initializer); err != nil {
			return nil, err
		}
		for _, elem := range sym.definition.ArrayInit {
			if err := visitExpr(elem.Expr); err != nil {
				return nil, err
			}
		}
	}
	goABICallees, err := checkGoABIProgram(program, definitions, inlineDefinitions, objectDefinitions)
	if err != nil {
		return nil, err
	}
	program.UsesUnwind = usesUnwind
	if usesUnwind {
		for _, sym := range definitions {
			a := analyzeUnwind(sym.definition.Definition)
			// Entries from outside nyancc's chain: a function whose address is
			// taken, an extern "Go" entry, and any external definition (a
			// native caller can link against it, or the host can call it by
			// name) other than the roots of a chain (main, _start). The
			// prologue of such a function tells a nyancc caller from any other
			// by the return address (library/unwind.c).
			entry := addressTaken[sym.symbol] || sym.goEntry || goABICallees[sym.symbol]
			if exportedEntries && !sym.definition.Internal && !IsChainRoot(sym.definition.Name) {
				entry = true
			}
			if entry && a.calls && !sym.definition.GoABI && !sym.definition.Definition.Library && !strings.HasPrefix(sym.definition.Name, "__nyancc_") {
				// A function without calls cannot be unwound through.
				def := sym.definition.Definition
				def.Boundary = true
				def.PlainScopes = a.actions == 0 && !a.hasTry
				if def.UnwindName == nil {
					def.UnwindName, def.unwindObject = newUnwindNameObject(def.Name)
				}
				if def.unwindObject != nil {
					// A name for messages, as a private data object of the link.
					symbol := "$unwind$name$" + sym.symbol
					program.Objects = append(program.Objects, LinkedIntObject{Symbol: symbol, Declaration: def.unwindObject})
					program.ObjectTargets[def.unwindObject] = symbol
				}
			}
		}
	}
	return program, nil
}

// IsChainRoot reports whether a function is where a program's own chain
// starts (the hosted main, a freestanding _start and the generated start
// routine that calls it): whatever called it has no nyancc frames beyond.
func IsChainRoot(name string) bool {
	return name == "main" || name == "_start" || name == FreestandingStartSymbol
}

func hasObjectInitializer(decl *IntObjectDecl) bool {
	return decl.Initializer != nil || decl.ArrayInit != nil
}

// walkIntFunctionExpressions calls visit for every expression reachable from a
// function body, parameter bounds and statements, in the shape linking checks
// them.
func walkIntFunctionExpressions(fn *IntFunction, visit func(*IntExpression)) {
	var stmt func(*IntStatement)
	var expr func(*IntExpression)
	expr = func(e *IntExpression) {
		if e == nil {
			return
		}
		visit(e)
		stmt(e.Body)
		for _, bound := range e.Bounds {
			expr(bound.Expr)
		}
		expr(e.Left)
		expr(e.Right)
		expr(e.Otherwise)
		for _, arg := range e.Arguments {
			expr(arg)
		}
		for _, elem := range e.CompoundInit {
			expr(elem.Expr)
		}
	}
	stmt = func(s *IntStatement) {
		if s == nil {
			return
		}
		for _, bound := range s.Bounds {
			expr(bound.Expr)
		}
		expr(s.Expr)
		expr(s.Update)
		for _, elem := range s.ArrayInit {
			expr(elem.Expr)
		}
		for _, child := range s.Statements {
			stmt(child)
		}
		stmt(s.ThenBranch)
		stmt(s.ElseBranch)
	}
	for _, param := range fn.Params {
		for _, bound := range param.Bounds {
			expr(bound.Expr)
		}
	}
	expr(fn.Body)
	for _, s := range fn.Statements {
		stmt(s)
	}
}

// pruneUnreferencedInlineStatics drops definitions of functions with internal
// linkage declared inline that no other retained code references. Header
// libraries define many such helpers, and they often call external functions
// that the program never links; implementations that drop unused static inline
// functions never see those references.
func pruneUnreferencedInlineStatics(program *LinkedIntProgram, definitions []*intLinkSymbol, inlines []*IntFunction, objects []*intLinkObject) []*intLinkSymbol {
	droppable := make(map[string]*intLinkSymbol)
	for _, sym := range definitions {
		if d := sym.definition; d.Internal && d.inlineSpecified {
			droppable[sym.symbol] = sym
		}
	}
	if len(droppable) == 0 {
		return definitions
	}
	reached := make(map[string]bool)
	var work []*IntFunction
	visit := func(e *IntExpression) {
		if e.Callee == nil {
			return
		}
		target, ok := program.Targets[e.Callee]
		if !ok {
			return
		}
		if sym := droppable[target]; sym != nil && !reached[target] {
			reached[target] = true
			work = append(work, sym.definition.Definition)
		}
	}
	for _, sym := range definitions {
		if droppable[sym.symbol] == nil {
			walkIntFunctionExpressions(sym.definition.Definition, visit)
		}
	}
	for _, fn := range inlines {
		walkIntFunctionExpressions(fn, visit)
	}
	for _, obj := range objects {
		walkIntFunctionExpressions(&IntFunction{Body: obj.definition.Initializer, Statements: []*IntStatement{{ArrayInit: obj.definition.ArrayInit}}}, visit)
	}
	for len(work) > 0 {
		fn := work[len(work)-1]
		work = work[:len(work)-1]
		walkIntFunctionExpressions(fn, visit)
	}
	kept := definitions[:0:0]
	for _, sym := range definitions {
		if droppable[sym.symbol] == nil || reached[sym.symbol] {
			kept = append(kept, sym)
		}
	}
	return kept
}
