package frontend

// Go call-outs: an undefined extern "Go" prototype is a call to a Go function
// that the embedder supplies in NativeSymbols.GoFunctions. Only [[nyancc::go_abi]]
// bodies can call one (generated code reaches a Go function with a Go-ABI
// call on the goroutine stack; a C-ABI body would need a callback thunk, which
// does not exist). The signature is checked against the prototype when the
// program is compiled.

import (
	"fmt"
	"reflect"
	"regexp"
	"runtime"
)

// GoCallout is a resolved call-out target.
type GoCallout struct {
	name  string
	Entry uintptr
	typ   reflect.Type
}

// isGoCalloutDecl reports whether the symbol of an undefined function has an
// extern "Go" declaration.
func isGoCalloutDecl(external map[string]*intLinkSymbol, decl *IntFunctionDecl) bool {
	if sym := external[decl.Name]; sym != nil {
		return sym.goEntry && sym.definition == nil
	}
	return decl.GoEntry
}

var goClosureName = regexp.MustCompile(`\.func\d+(\.\d+)*$|-fm$|\.gowrap\d+$`)

func (program *LinkedIntProgram) resolveGoCallout(decl *IntFunctionDecl, symbol string, natives NativeSymbols) (*GoCallout, error) {
	if program.goCallouts == nil {
		program.goCallouts = make(map[string]*GoCallout)
	}
	if known := program.goCallouts[symbol]; known != nil {
		return known, nil
	}
	fail := func(format string, args ...any) error {
		return decl.Pos.Errorf("extern \"Go\" function %q: %s", decl.Name, fmt.Sprintf(format, args...))
	}
	value, ok := natives.GoFunctions[decl.Name]
	if !ok {
		return nil, fail("declared but not defined, and NativeSymbols.GoFunctions has no Go function of that name to call")
	}
	fn := reflect.ValueOf(value)
	if !fn.IsValid() || fn.Kind() != reflect.Func || fn.IsNil() {
		return nil, fail("NativeSymbols.GoFunctions[%q] is %T, not a Go function", decl.Name, value)
	}
	entry := fn.Pointer()
	if f := runtime.FuncForPC(entry); f == nil || goClosureName.MatchString(f.Name()) {
		name := "an unknown function"
		if f != nil {
			name = f.Name()
		}
		return nil, fail("NativeSymbols.GoFunctions[%q] is %s: a Go call-out needs a top-level function, not a closure, a method value or a callback", decl.Name, name)
	}
	function := DeclarationFunctionType(decl).Function
	typ := fn.Type()
	if function.Variadic || typ.IsVariadic() {
		return nil, fail("a variadic function cannot be called through a Go call-out")
	}
	if len(function.Params) != typ.NumIn() {
		return nil, fail("the prototype takes %d parameters and the Go function %s takes %d", len(function.Params), typ, typ.NumIn())
	}
	if limit := program.Target.GoABICallArguments(); len(function.Params) > limit {
		return nil, fail("%d parameters; a Go call takes at most %d on this host", len(function.Params), limit)
	}
	for i, param := range function.Params {
		if param.Typ.IsMemoryValue() || !MatchesGoScalar(param.Typ, typ.In(i)) {
			return nil, fail("parameter %d has C type %s, which Go type %s does not represent (scalars only: integers of the same width and signedness, floats, bool, uintptr for pointers; a Go pointer cannot cross)", i+1, param.Typ.Name, typ.In(i))
		}
	}
	switch {
	case function.Result.IsVoid():
		if typ.NumOut() != 0 {
			return nil, fail("the prototype returns void and the Go function %s returns a value", typ)
		}
	case function.Result.IsMemoryValue() || typ.NumOut() != 1 || !MatchesGoScalar(function.Result, typ.Out(0)):
		return nil, fail("the prototype returns %s, which the results of Go function %s do not represent (one scalar of the same width and signedness, a float, bool, or uintptr for a pointer; a Go pointer cannot cross)", function.Result.Name, typ)
	}
	callout := &GoCallout{name: decl.Name, Entry: entry, typ: typ}
	program.goCallouts[symbol] = callout
	return callout, nil
}
