package nyancc

import (
	_ "embed"
	"fmt"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

const (
	freestandingTLSInitSymbol = "__nyancc_freestanding_tls_init"
	freestandingTLSMapSymbol  = "__nyancc_freestanding_tls_map"
	freestandingTLSSetSymbol  = "__nyancc_freestanding_tls_set"
)

//go:embed library/freestanding_tls.c
var freestandingTLSImplementation string

func freestandingTLSUnit(arch string) TranslationUnit {
	source := freestandingTLSImplementation
	if arch == "amd64" || arch == "386" {
		source = "#define __NYANCC_FREESTANDING_TLS_VARIANT_II 1\n" + source
	}
	return TranslationUnit{Source: source, Options: SourceOptions{Name: "<nyancc/freestanding_tls.c>"}}
}

// EmitFreestandingExecutableObjectUnits emits a Linux C ABI ELF object with
// a kernel entry for static non-PIE linking without startup files. The entry
// initializes the initial thread's TLS and calls the external C _start.
// _start takes either void or (int, char **) and returns int or void.
// Returning an int supplies the process exit status. A void return exits
// with status zero.
func EmitFreestandingExecutableObjectUnits(sources []TranslationUnit, spec compile.TargetSpec) ([]byte, error) {
	return emitObjectUnits(sources, spec, abi.C, objectFreestandingEntry)
}

func emitFreestandingExecutableObject(object *elfObject, linked *frontend.LinkedIntProgram, target compile.Target, align int) ([]byte, error) {
	var start *frontend.IntFunction
	for _, fn := range linked.Functions {
		switch fn.Symbol {
		case "_start":
			start = fn.Definition
		case FreestandingStartSymbol, freestandingTLSMapSymbol, freestandingTLSSetSymbol:
			return nil, fmt.Errorf("function %q conflicts with the freestanding startup symbol", fn.Symbol)
		}
	}
	for _, symbol := range linked.ObjectTargets {
		if symbol == FreestandingStartSymbol {
			return nil, fmt.Errorf("object %q conflicts with the freestanding startup symbol", symbol)
		}
	}
	if start == nil {
		return nil, fmt.Errorf("freestanding executable requires an external definition of _start")
	}
	arch := target.Architecture()
	arity, returnsStatus := freestandingEntrySignature(start, arch)
	if arity < 0 {
		return nil, fmt.Errorf("freestanding _start must take void or (int, char **) and return int or void")
	}
	entry, err := encodeFreestandingEntry(arch, FreestandingStartSymbol, "_start", freestandingTLSInitSymbol, arity == 2, returnsStatus)
	if err != nil {
		return nil, err
	}
	delete(linked.Exports, freestandingTLSInitSymbol)
	functions, err := compileObjectFunctions(linked, target, abi.C)
	if err != nil {
		return nil, err
	}
	helpers, err := freestandingTLSHelpers(target)
	if err != nil {
		return nil, err
	}
	functions = append(functions, helpers...)
	object.absoluteRodata = true
	return writeLinkedObject(object, linked, append(functions, entry), align)
}
