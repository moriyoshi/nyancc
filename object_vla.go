package nyancc

import (
	"fmt"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/moriyoshi/nyanjit/backend/goregister"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/moriyoshi/nyanjit/ir"
)

// Keep the runtime helpers private so automatic storage in freestanding
// objects does not require a libc allocation API. Each live object owns its
// mapping, and the usual scope-exit lowering releases it.
func objectVLAFunctions(target compile.Target) ([]objectFunction, error) {
	templates, err := freestandingVLATemplates(target)
	if err != nil {
		return nil, err
	}
	functions := make([]objectFunction, 0, len(templates))
	for _, template := range templates {
		functions = append(functions, objectFunction{name: template.name, internal: true, template: template.template})
	}
	return functions, nil
}

// freestandingVLATemplates provides the same allocation helpers to object
// emission and the JIT, without relying on hosted allocation functions.
func freestandingVLATemplates(target compile.Target) ([]intNativeTemplate, error) {
	var mmap, munmap uintptr
	var trap []byte
	switch target.Architecture() {
	case "amd64":
		mmap, munmap = 9, 11
		trap = []byte{0x0f, 0x0b} // ud2
	case "arm64":
		mmap, munmap = 222, 215
		trap = []byte{0x00, 0x00, 0x20, 0xd4} // brk #0
	case "386":
		// mmap2 takes the offset in pages (0 here); the old mmap would
		// need an argument block.
		mmap, munmap = 192, 91
		trap = []byte{0x0f, 0x0b} // ud2
	default:
		return nil, fmt.Errorf("freestanding automatic storage is unavailable on %s", target.Architecture())
	}
	config := compile.Func{
		ABI: abi.C, Context: compile.ContextExternal,
		Stack: compile.StackPolicy{Practice: abi.StackPlatform, BytesAvailable: 4096},
	}
	templates := []intNativeTemplate{{
		name:     vlaAbortSymbol,
		template: execution.NewTemplate(trap, nil, nil, execution.CodeOptions{ABI: abi.C, Foreign: true}, goregister.Frame{}),
		frame:    leafFrame(target.Architecture(), len(trap)),
	}}
	for _, helper := range []struct {
		name    string
		arity   int
		builder *nyanjit.Builder
	}{
		{vlaAllocSymbol, 3, buildVLAAllocation(target.Architecture(), mmap)},
		{vlaFreeSymbol, 1, buildVLARelease(target.Architecture(), munmap)},
	} {
		program, err := helper.builder.Finish()
		if err != nil {
			return nil, fmt.Errorf("build automatic storage helper %s: %w", helper.name, err)
		}
		stub, err := compileIntTemplate(target, loweredIntFunction{program: program}, config, helper.name)
		if err != nil {
			return nil, fmt.Errorf("encode automatic storage helper %s: %w", helper.name, err)
		}
		// Syscalls require external lowering, but these known self-contained
		// helpers also run on the JIT's foreign stack. Repackage the linked
		// code as a foreign template so it can be bound in this process.
		code, err := stub.template.Bytes(nil)
		if err != nil {
			return nil, fmt.Errorf("link automatic storage helper %s: %w", helper.name, err)
		}
		report := stub.template.Report()
		stub.template = execution.NewTemplate(code, report, nil, execution.CodeOptions{
			ABI: abi.C, Foreign: true, Signature: wordSignature(helper.arity),
			StackBytes: report.StackBytes(), WorkspaceBytes: report.WorkspaceBytes(),
		}, goregister.Frame{})
		templates = append(templates, stub)
	}
	return templates, nil
}

// The mapping helper records the base and the length in the two words below
// the block it returns: 16 bytes on the LP64 targets, 8 on 386.
func vlaMappingHeaderSize(architecture string) uintptr { return uintptr(wordBits(architecture) / 4) }

func buildVLAAllocation(architecture string, mmap uintptr) *nyanjit.Builder {
	b := nyanjit.NewBuilder()
	bits := wordBits(architecture)
	word := uintptr(bits / 8)
	headerSize := vlaMappingHeaderSize(architecture)
	constant := func(v uintptr) nyanjit.Value { return b.ConstBits(bits, uint64(v)) }
	// A system call takes native-width values (the low words on 386).
	native := func(v nyanjit.Value) nyanjit.Value {
		if bits == 64 {
			return v
		}
		return b.CastUnsigned(v, 64)
	}
	slot, alignment, size := b.ParamBits(bits), b.ParamBits(bits), b.ParamBits(bits)
	failure, mapStorage, initialize := b.NewLabel(), b.NewLabel(), b.NewLabel()

	// Alignment is a power of two and at least eight, as set by frame
	// lowering. Reserve both the header and worst-case alignment padding.
	padding := b.Add(alignment, constant(headerSize-1))
	length := b.Add(size, padding)
	b.Branch(b.Compare(length, ir.BranchBelow, size), failure)
	b.Jump(mapStorage)
	b.Bind(mapStorage)
	const protReadWrite = 0x3
	const mapPrivateAnonymous = 0x22
	zero := constant(0)
	result := b.Syscall(b.ConstBits(64, uint64(mmap)), native(zero), native(length), b.ConstBits(64, protReadWrite),
		b.ConstBits(64, mapPrivateAnonymous), b.ConstBits(64, ^uint64(0)), native(zero))
	// Linux returns -errno in the range [-4095, -1] on failure (the 32-bit
	// result is sign-extended on 386).
	b.Branch(b.Compare(result, ir.BranchAboveEqual, b.ConstBits(64, ^uint64(4094))), failure)
	b.Jump(initialize)
	b.Bind(initialize)
	base := result
	if bits != 64 {
		base = b.CastUnsigned(result, bits)
	}
	address := b.And(b.Add(base, padding), b.Sub(zero, alignment))
	header := b.Sub(address, constant(headerSize))
	b.StoreBits(header, base)
	b.StoreBits(b.Add(header, constant(word)), length)
	b.StoreBits(slot, address)
	b.Return(zero)

	b.Bind(failure)
	b.Return(b.ConstBits(bits, 1))
	return b
}

func buildVLARelease(architecture string, munmap uintptr) *nyanjit.Builder {
	b := nyanjit.NewBuilder()
	bits := wordBits(architecture)
	word := uint64(bits / 8)
	address := b.ParamBits(bits)
	header := b.Sub(address, b.ConstBits(bits, uint64(vlaMappingHeaderSize(architecture))))
	base := b.LoadBits(header, bits)
	length := b.LoadBits(b.Add(header, b.ConstBits(bits, word)), bits)
	if bits != 64 {
		base, length = b.CastUnsigned(base, 64), b.CastUnsigned(length, 64)
	}
	b.Syscall(b.ConstBits(64, uint64(munmap)), base, length)
	b.Return(b.ConstBits(bits, 0))
	return b
}
