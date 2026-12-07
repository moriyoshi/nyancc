package frontend

// [[nyancc::go_abi]]: a function whose body is lowered with the Go ABI
// (docs/STUDY-go-abi.md). It runs on the goroutine stack, in a registered
// managed frame, and reaches C functions through cross-calls. This file holds
// the declaration-level rules; the link-level and body-level restrictions are
// in go_abi_check.go and the lowering hooks in lowering.go.

// checkGoABIDeclaration applies the rules that depend on the declarator and
// the specifiers of one declaration that carries the attribute.
func (p *intParser) checkGoABIDeclaration(attr *cAttribute, name string, pos SourcePosition, typ CType, specifiers cStorage, inDeclaratorList bool) error {
	switch {
	case name == "main":
		return p.tokenErrorf(attr.tok, "%q cannot be %s: the hosted program entry runs on the C stack", name, attr.display())
	case typ.Function != nil && typ.Function.Variadic:
		return p.tokenErrorf(attr.tok, "variadic function %q cannot be %s: a Go-ABI entry takes a fixed argument list", name, attr.display())
	case specifiers.inline:
		return p.tokenErrorf(attr.tok, "inline function %q cannot be %s: a C caller could inline the body and lose the Go ABI", name, attr.display())
	}
	return nil
}

// checkGoABIAgreement requires every declaration of a function to say the same
// about the attribute, as for noreturn the first one decides.
func checkGoABIAgreement(decl *IntFunctionDecl, attr *cAttribute, name string, pos SourcePosition) error {
	switch {
	case attr != nil && !decl.GoABI:
		return attr.tok.Pos.Errorf("first declaration of %q must specify %s%s", name, attr.display(), attr.tok.ExpansionNote())
	case attr == nil && decl.GoABI:
		return pos.Errorf("declaration of %q must specify nyancc::go_abi like the declaration at %s", name, PosString(decl.GoABIPos))
	}
	return nil
}

// checkGoABIDecl applies the rules between the attribute and the other
// attributes of a function once all of its declarations so far are merged.
func (p *intParser) checkGoABIDecl(decl *IntFunctionDecl) error {
	if !decl.GoABI {
		return nil
	}
	if decl.Signal.Handler != nil {
		return p.tokenErrorf(*decl.Signal.Handler, "%q cannot be both nyancc::signal_handler and nyancc::go_abi: a signal handler runs on whatever stack the signal arrives on", decl.Name)
	}
	if decl.Signal.Safe != nil {
		return p.tokenErrorf(*decl.Signal.Safe, "%q cannot be both nyancc::async_signal_safe and nyancc::go_abi: Go-ABI bodies reach the Go runtime", decl.Name)
	}
	return nil
}

// checkGoABIBlockDeclaration: a block-scope function declaration cannot carry
// the attribute, and must not hide it from a visible declaration.
func (p *intParser) checkGoABIBlockDeclaration(name string, pos SourcePosition, attrs []cAttribute) error {
	if attr := goABIAttribute(attrs, p.declaratorAttributes); attr != nil {
		return p.tokenErrorf(attr.tok, "%s applies only to file-scope function declarations", attr.display())
	}
	if decl := p.linkedFunctions[name]; decl != nil && decl.GoABI {
		return pos.Errorf("declaration of %q must specify nyancc::go_abi like the declaration at %s", name, PosString(decl.GoABIPos))
	}
	return nil
}

// noteGoABI merges the attribute of one declaration into its symbol and
// requires all declarations, in any translation unit, to agree.
func (sym *intLinkSymbol) noteGoABI(decl *IntFunctionDecl) error {
	first := sym.declaration
	switch {
	case decl.GoABI && !first.GoABI:
		return decl.GoABIPos.Errorf("declaration of %q is [[nyancc::go_abi]] but the declaration at %s is not: all declarations of a function must agree", decl.Name, PosString(first.Pos))
	case !decl.GoABI && first.GoABI:
		return decl.Pos.Errorf("declaration of %q is not [[nyancc::go_abi]] but the declaration at %s is: all declarations of a function must agree", decl.Name, PosString(first.GoABIPos))
	}
	if decl.GoABI && sym.goABI == nil {
		sym.goABI = decl
	}
	return nil
}
