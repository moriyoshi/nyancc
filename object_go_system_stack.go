package nyancc

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/machine"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func emitGoSystemStackObject(e *elfObject, linked *frontend.LinkedIntProgram, target compile.Target, align int) ([]byte, error) {
	workers := *linked
	workers.Functions = slices.Clone(linked.Functions)
	workers.Targets = maps.Clone(linked.Targets)
	workerNames := make(map[string]string)
	var gateways []objectFunction
	marked := len(linked.GoExports) != 0
	for i, fn := range linked.Functions {
		name := fn.Definition.Name
		if linked.Exports[name] != fn.Symbol || e.libraryFunctions[fn.Symbol] || marked && !linked.GoExports[name] {
			continue
		}
		worker := "$go$cbody$" + fn.Symbol
		workers.Functions[i].Symbol = worker
		gateway, err := goSystemStackGateway(&workers, target.Architecture(), fn, worker)
		if err != nil {
			return nil, err
		}
		gateways = append(gateways, gateway)
		workerNames[fn.Symbol] = worker
	}
	if len(gateways) == 0 {
		return nil, fmt.Errorf("Go system-stack object requires an externally linked function definition")
	}
	for decl, symbol := range workers.Targets {
		if worker, ok := workerNames[symbol]; ok {
			workers.Targets[decl] = worker
		} else if decl.GoEntry && linked.UndefinedFunctions[symbol] {
			return nil, decl.Pos.Errorf("Go system-stack object cannot call undefined Go entry %q as a C function", decl.Name)
		}
	}
	// Keep the original exports map so each body behind a Go entry stays
	// ELF-local and the remaining C definitions keep external linkage.
	functions, err := compileObjectFunctions(&workers, target, abi.C)
	if err != nil {
		return nil, err
	}
	return writeLinkedObject(e, &workers, append(functions, gateways...), align)
}

func goSystemStackGateway(linked *frontend.LinkedIntProgram, arch string, fn frontend.LinkedIntFunction, worker string) (objectFunction, error) {
	def := fn.Definition
	if def.Variadic {
		return objectFunction{}, fmt.Errorf("emit %s: Go system-stack entries require nonvariadic signatures", def.Name)
	}
	var code []byte
	var relocations []machine.Relocation
	var err error
	if goSystemStackUsesFrame(def) {
		code, relocations, err = encodeGoSystemStackFrameGateway(linked, arch, def, worker)
	} else {
		code, relocations, err = encodeGoSystemStackGateway(arch, def, worker)
		if errors.Is(err, errScalarGatewayFrame) {
			code, relocations, err = encodeGoSystemStackFrameGateway(linked, arch, def, worker)
		}
	}
	if err != nil {
		return objectFunction{}, fmt.Errorf("encode Go system-stack entry %s: %w", def.Name, err)
	}
	return objectFunction{name: fn.Symbol, code: code, relocs: relocations, frame: objectFrame{reason: "Go register ABI gateway"}}, nil
}
