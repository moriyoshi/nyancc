package nyancc

import (
	"strconv"

	"github.com/nyanjit/nyancc/internal/frontend"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/ir"
)

// Word-width helpers. A C pointer, size_t and ptrdiff_t are one word of the
// target (64 bits except on 386, where they are 32), and so is every address
// the lowering computes. The C values of the lowering have that fixed width;
// the Builder's native values (symbols, frame and return addresses, the
// entry parameters that carry addresses, checkpoint operands) take the
// target's pointer width when the program is lowered, so they meet the C
// values at a cast: addressWord narrows a native value to the word, and
// checkpointOperand makes a word native. Address operands, call targets and
// call arguments take either form. NyanJIT lowers a same-width cast as a
// register copy, so foldNativeCasts rewrites the casts of symbols and
// addresses into fixed-width copies of their source after Finish. Everything
// here is the identity on the LP64 targets except those casts.

// hostNativeBits is the pointer width of the Go process that builds and binds
// the program: the width of its memory cells (32 on a GOARCH=386 host).
const hostNativeBits = strconv.IntSize

// wordBits is the width of a C pointer on the architecture.
func wordBits(architecture string) uint8 {
	if architecture == "386" {
		return 32
	}
	return 64
}

// addressBits is the width of the addresses the lowering computes.
func (l *intLowerer) addressBits() uint8 { return wordBits(l.architecture) }

// ptrdiffType and sizeType are ptrdiff_t and size_t of the target: the types
// with the width of a pointer.
func (l *intLowerer) ptrdiffType() frontend.CType {
	return frontend.TargetFor(l.architecture).PtrdiffType()
}

func (l *intLowerer) sizeType() frontend.CType {
	return frontend.TargetFor(l.architecture).SizeType()
}

func (l *intLowerer) wordConst(value uint64) nyanjit.Value {
	bits := wordBits(l.architecture)
	if bits < 64 {
		value &= 1<<bits - 1
	}
	return l.b.ConstBits(bits, value)
}

// symbol is the address of a named symbol, a word wide.
func (l *intLowerer) symbol(name string) nyanjit.Value {
	return l.addressWord(l.b.Symbol(name))
}

// addressWord narrows a native value (a symbol, a frame or return address) to
// the target's word: a no-op on the 64-bit targets.
func (l *intLowerer) addressWord(value nyanjit.Value) nyanjit.Value {
	return l.b.CastUnsigned(value, wordBits(l.architecture))
}

// callTarget is a word address in the form a call takes it: a 64-bit word is
// accepted as it is, a 32-bit one is made native.
func (l *intLowerer) callTarget(target nyanjit.Value) nyanjit.Value {
	if wordBits(l.architecture) == 64 {
		return target
	}
	return l.b.CastNative(target)
}

// loadWord loads a pointer or size_t stored at address.
func (l *intLowerer) loadWord(address nyanjit.Value) nyanjit.Value {
	return l.b.LoadBits(address, wordBits(l.architecture))
}

// storeWord stores a pointer or size_t at address.
func (l *intLowerer) storeWord(address, value nyanjit.Value) {
	l.b.StoreBits(address, value)
}

// foldNativeCasts rewrites each narrowing of a native symbol, stack address,
// frame address or return address to the target's word as a fixed-width copy
// of the source: the same instruction the lowering emitted before the Builders
// produced native values. NyanJIT lowers a same-width cast as a register
// copy, so without the fold every use of a symbol would cost a move.
func foldNativeCasts(program *ir.SealedProgram, bits uint8) (*ir.SealedProgram, error) {
	var raw *ir.Program
	instructions := program.Instructions()
	for i, instr := range instructions {
		if instr.Op != ir.OpCastUnsigned || instr.Bits != bits || instr.A < 0 || instr.A >= i {
			continue
		}
		source := instructions[instr.A]
		if source.Bits != ir.NativeWidth {
			continue
		}
		switch source.Op {
		case ir.OpConst:
			if source.Symbol == "" {
				continue
			}
		case ir.OpStackAddress, ir.OpFrameAddress, ir.OpReturnAddress:
		default:
			continue
		}
		if raw == nil {
			raw = program.Clone()
		}
		source.Type, source.Bits = ir.Scalar(bits), bits
		raw.Instructions[i] = source
	}
	if raw == nil {
		return program, nil
	}
	return ir.SealOwned(raw)
}

// unsupported386 is the error of a construct the 386 code generator does not
// cover yet.
func unsupported386(what string) error {
	return &unsupported386Error{what}
}

type unsupported386Error struct{ what string }

func (e *unsupported386Error) Error() string { return "not yet supported on 386: " + e.what }

func (l *intLowerer) ilp32() bool { return l.architecture == "386" }

// checkpointOperand makes a word native, the form the checkpoint operations
// take.
func (l *intLowerer) checkpointOperand(address nyanjit.Value) nyanjit.Value {
	return l.b.CastNative(address)
}

// callSlot loads the address a call slot holds (a 64-bit cell of the bound
// program), in the form a call takes it as its target: calls accept a 64-bit
// target on every architecture.
func callSlot(b *nyanjit.Builder, name string) nyanjit.Value {
	return b.Load64(b.Symbol(name))
}

// loadNativeWord and storeNativeWord access a pointer-sized cell of the
// process the program is bound into: hostNativeBits wide in memory, native in
// registers.
func loadNativeWord(b *nyanjit.Builder, address nyanjit.Value) nyanjit.Value {
	return b.CastNative(b.LoadBits(address, hostNativeBits))
}

func storeNativeWord(b *nyanjit.Builder, address, value nyanjit.Value) {
	b.StoreBits(address, b.CastUnsigned(value, hostNativeBits))
}
