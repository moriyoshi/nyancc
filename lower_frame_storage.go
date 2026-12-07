package nyancc

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/moriyoshi/nyanjit/backend/goregister"
	"github.com/moriyoshi/nyanjit/backend/machine"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/moriyoshi/nyanjit/ir"
	"github.com/nyanjit/nyancc/internal/frontend"
)

const (
	frameBaseSymbol  = stackSymbolPrefix + "0"
	frameCallSymbol  = "c:frame:call"
	objectMoveSymbol = "c:object:memmove"
	objectZeroSymbol = "c:object:memset"
)

type frameStorage struct {
	bytes   int
	offsets []int
}

func largeFrameStorage(areas []ir.StackArea) (*frameStorage, error) {
	// Foreign code has a one-page frame limit in NyanJIT. Leave room for
	// its register spills, frame record, and outgoing call.
	const inlineBytes = 2048
	var stackBytes int
	for _, area := range areas {
		if area.Bytes > inlineBytes-stackBytes {
			stackBytes = inlineBytes + 1
			break
		}
		stackBytes += (area.Bytes + 7) &^ 7
		if area.Align > 8 {
			stackBytes += 8
		}
	}
	if stackBytes <= inlineBytes {
		return nil, nil
	}
	frame := &frameStorage{offsets: make([]int, len(areas))}
	for i, area := range areas {
		offset, ok := frontend.AlignRecordSize(frame.bytes, area.Align)
		if !ok || area.Bytes > math.MaxInt-offset {
			return nil, fmt.Errorf("automatic storage exceeds target size limit")
		}
		frame.offsets[i] = offset
		frame.bytes = offset + area.Bytes
	}
	return frame, nil
}

// The packed entry calls a native trampoline which probes and reserves
// the large area, then passes its base as the second C argument. Restoring
// a saved stack pointer with longjmp unwinds the area along with the frame.
func frameEntryTemplate(target compile.Target, config compile.Func, params, results []abi.Word, name, body string, size int) (intNativeTemplate, error) {
	if target.Architecture() == "386" {
		return frameEntry386(name, body, size, params, results), nil
	}
	b := nyanjit.NewBuilder()
	// The 386 target returned above: the words are 64 bits.
	packed := b.ParamBits(64)
	entry := callSlot(b, frameCallSymbol)
	callee := b.Load64(b.Symbol(body))
	if len(results) != 0 {
		b.Results(results...)
	}
	word := abi.Word{Bits: 64}
	call := abi.Signature{Params: []abi.Word{word, word, word}, Results: []abi.Word{word}}
	if len(results) != 0 && results[0].Kind == abi.WordFloat {
		call.Results = results
	}
	b.Return(b.Call(abi.C, entry, call, callee, packed, b.ConstBits(64, uint64(size)))[0])
	program, err := b.Finish()
	if err != nil {
		return intNativeTemplate{}, err
	}
	return compileIntTemplate(target, loweredIntFunction{program: program, results: results}, config, name)
}

func bindObjectStorage(library *hostedLibrary, functions, overrides map[string]uintptr) error {
	for _, binding := range []struct{ symbol, native string }{
		{objectMoveSymbol, "memmove"}, {objectZeroSymbol, "memset"},
	} {
		addr := overrides[binding.symbol]
		if addr == 0 {
			var err error
			addr, err = library.resolve(binding.native)
			if err != nil {
				return err
			}
		}
		functions[binding.symbol] = addr
	}
	return nil
}

// frameEntry386 is the entry of a 386 function whose frame is too large for
// NyanJIT's: cdecl code that calls the page-probing trampoline with the body,
// the address of the entry's own incoming words and the storage size, and
// returns what the body returned (EAX, EDX and st(0) survive the trampoline).
// The body takes (incoming words, storage base) and leaves them to its caller.
// At entry ESP is 12 modulo 16; the three pushed words make the call aligned.
func frameEntry386(name, body string, size int, params, results []abi.Word) intNativeTemplate {
	var code []byte
	var relocs []machine.Relocation
	code = append(code, 0x8d, 0x44, 0x24, 0x04) // lea eax, [esp+4]
	code = append(code, 0x68)                   // push size
	code = binary.LittleEndian.AppendUint32(code, uint32(size))
	code = append(code, 0x50)             // push eax
	code = append(code, 0xb9, 0, 0, 0, 0) // mov ecx, &body slot (R_386_32)
	relocs = append(relocs, machine.Relocation{Symbol: body, Offset: len(code) - 5, Encoding: machine.Reloc386Immediate})
	code = append(code, 0x8b, 0x09, 0x51) // mov ecx, [ecx]; push ecx
	code = append(code, 0xb9, 0, 0, 0, 0) // mov ecx, &trampoline slot
	relocs = append(relocs, machine.Relocation{Symbol: frameCallSymbol, Offset: len(code) - 5, Encoding: machine.Reloc386Immediate})
	code = append(code, 0x8b, 0x09, 0xff, 0xd1) // mov ecx, [ecx]; call ecx
	code = append(code, 0x83, 0xc4, 0x0c)       // add esp, 12
	code = append(code, 0xc3)                   // ret
	if len(results) == 0 {
		results = []abi.Word{{Bits: 32}}
	}
	options := execution.CodeOptions{ABI: abi.C, Signature: abi.Signature{Params: params, Results: results}, Foreign: true}
	return intNativeTemplate{name: name, template: execution.NewTemplate(code, nil, relocs, options, goregister.Frame{}), frame: leafFrame("386", len(code))}
}

// frameEntryParams are the declared parameter words of a large-frame entry.
// A 386 function whose words are read from the incoming image (records,
// variadic, many arguments) has no scalar entry: one word stands in.
func frameEntryParams(def *frontend.IntFunction) []abi.Word {
	if needsIncomingImage386(def) {
		return []abi.Word{{Bits: 32}}
	}
	return entryParams(def.Params)
}

// needsIncomingImage386 says whether a 386 function reads its arguments from
// the incoming image rather than as scalar entry parameters: it is variadic,
// takes or returns a record, complex value or long double, or has more
// arguments than NyanJIT's C entries take.
func needsIncomingImage386(def *frontend.IntFunction) bool {
	return def.Variadic || recordSignature(def.Result, def.Params) || len(def.Params) > min(abi.MaxArgumentsFor("386"), abi.MaxArguments())
}
