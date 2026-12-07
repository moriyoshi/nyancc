package nyancc

import (
	"bytes"
	"fmt"

	"github.com/moriyoshi/nyanjit/compile"
)

// Call frame tables of the functions whose machine code nyancc writes itself,
// as opposed to the ones NyanJIT compiles and describes
// (compile.Unit.FrameTable). Each is written next to the bytes it describes;
// the rows are the state after each instruction that moves the stack
// pointer, saves or restores a register named in the table.

// frameTrace collects rows in order of offset, skipping a row that repeats
// the state of the one before it and letting a later row at the same offset
// replace an earlier one.
type frameTrace struct {
	rows []compile.FrameRow
}

func (t *frameTrace) at(offset int, row compile.FrameRow) {
	row.Offset = offset
	if n := len(t.rows); n != 0 {
		last := t.rows[n-1]
		if last.Offset == offset {
			t.rows = t.rows[:n-1]
			t.at(offset, row)
			return
		}
		if sameFrameState(last, row) {
			return
		}
	}
	t.rows = append(t.rows, row)
}

func sameFrameState(a, b compile.FrameRow) bool {
	if a.Undefined != b.Undefined || a.CFARegister != b.CFARegister || a.CFAOffset != b.CFAOffset || len(a.Saved) != len(b.Saved) {
		return false
	}
	for i := range a.Saved {
		if a.Saved[i] != b.Saved[i] {
			return false
		}
	}
	return true
}

// amd64FrameRow is the state with pushed bytes below the return address
// pushed: the CFA is RSP+8+pushed, and the return address is at CFA-8.
func amd64FrameRow(pushed int) compile.FrameRow {
	return compile.FrameRow{CFARegister: 7, CFAOffset: 8 + pushed, Saved: []compile.FrameSave{{Register: 16, Offset: -8}}}
}

// i386FrameRow is amd64FrameRow for 386: ESP, EIP at CFA-4. saves must
// not contain the return address, and are listed by increasing register.
func i386FrameRow(register uint16, offset int, saves ...compile.FrameSave) compile.FrameRow {
	all := append(append([]compile.FrameSave(nil), saves...), compile.FrameSave{Register: 8, Offset: -4})
	return compile.FrameRow{CFARegister: register, CFAOffset: offset, Saved: all}
}

// arm64FrameRow is the state with the CFA at SP+offset; saves are those of
// the caller's registers in the frame.
func arm64FrameRow(offset int, saves ...compile.FrameSave) compile.FrameRow {
	return compile.FrameRow{CFARegister: 31, CFAOffset: offset, Saved: saves}
}

// leafFrame describes code that keeps the stack pointer where the caller
// left it: the state at the entry, throughout.
func leafFrame(arch string, codeBytes int) objectFrame {
	switch arch {
	case "amd64":
		return handFrame(arch, codeBytes, amd64FrameRow(0))
	case "arm64":
		return handFrame(arch, codeBytes, arm64FrameRow(0))
	case "386":
		return handFrame(arch, codeBytes, i386FrameRow(4, 4))
	}
	return objectFrame{reason: "no call frame table for " + arch}
}

// endOfStackFrame marks code that has no caller to unwind to, as the
// process entry point of a freestanding executable does: the return address
// column is undefined (DW_CFA_undefined), the convention the dynamic linker
// and libgcc stop at.
func endOfStackFrame(arch string, codeBytes int) objectFrame {
	return handFrame(arch, codeBytes, compile.FrameRow{Undefined: true})
}

// objectFrameCallFrame is the table of objectFrameCall's code.
func objectFrameCallFrame(arch string, code []byte) objectFrame {
	switch arch {
	case "amd64":
		// push rbp; mov rbp, rsp: the frame is addressed from RBP while the
		// body of the function moves RSP, until pop rbp before the ret.
		return handFrame(arch, len(code),
			amd64FrameRow(0),
			compile.FrameRow{Offset: 1, CFARegister: 7, CFAOffset: 16, Saved: []compile.FrameSave{{Register: 6, Offset: -16}, {Register: 16, Offset: -8}}},
			compile.FrameRow{Offset: 4, CFARegister: 6, CFAOffset: 16, Saved: []compile.FrameSave{{Register: 6, Offset: -16}, {Register: 16, Offset: -8}}},
			compile.FrameRow{Offset: len(code) - 1, CFARegister: 7, CFAOffset: 8, Saved: []compile.FrameSave{{Register: 16, Offset: -8}}})
	case "arm64":
		// sub sp, sp, #16; stp x29, x30, [sp]; mov x29, sp; ...;
		// mov sp, x3; ldp x29, x30, [sp]; add sp, sp, #16; ret.
		record := []compile.FrameSave{{Register: 29, Offset: -16}, {Register: 30, Offset: -8}}
		return handFrame(arch, len(code),
			arm64FrameRow(0),
			compile.FrameRow{Offset: 4, CFARegister: 31, CFAOffset: 16},
			compile.FrameRow{Offset: 8, CFARegister: 31, CFAOffset: 16, Saved: record},
			compile.FrameRow{Offset: 12, CFARegister: 29, CFAOffset: 16, Saved: record},
			compile.FrameRow{Offset: len(code) - 8, CFARegister: 31, CFAOffset: 16},
			compile.FrameRow{Offset: len(code) - 4, CFARegister: 31})
	}
	return objectFrame{reason: "no call frame table for " + arch}
}

// tlsAccessorFrame is the table of the general-dynamic accessor of
// addTLSAccessor.
func tlsAccessorFrame(arch string, code []byte) objectFrame {
	switch arch {
	case "amd64":
		// sub rsp, 8 ... add rsp, 8; ret
		return handFrame(arch, len(code), withOffsets([]compile.FrameRow{amd64FrameRow(0), amd64FrameRow(8), amd64FrameRow(0)}, 0, 4, len(code)-1)...)
	case "arm64":
		// stp x29, x30, [sp, #-16]! ... ldp x29, x30, [sp], #16; ret
		return handFrame(arch, len(code), arm64FrameRow(0),
			compile.FrameRow{Offset: 4, CFARegister: 31, CFAOffset: 16, Saved: []compile.FrameSave{{Register: 29, Offset: -16}, {Register: 30, Offset: -8}}},
			compile.FrameRow{Offset: len(code) - 4, CFARegister: 31})
	case "386":
		// the local-exec accessor does not touch the stack pointer
		return leafFrame(arch, len(code))
	}
	return objectFrame{reason: "no call frame table for " + arch}
}

// withOffsets sets the offsets of rows built by amd64FrameRow and friends
// at the positions given in at.
func withOffsets(rows []compile.FrameRow, at ...int) []compile.FrameRow {
	if len(rows) != len(at) {
		panic(fmt.Sprintf("nyancc: %d rows for %d offsets", len(rows), len(at)))
	}
	for i := range rows {
		rows[i].Offset = at[i]
	}
	return rows
}

// adapter386Frame is the table of adapter386Code: a frame addressed from EBP
// after the prologue, with ESI and EDI pushed below the saved EBP.
func adapter386Frame(code []byte) objectFrame {
	return handFrame("386", len(code), withOffsets([]compile.FrameRow{
		i386FrameRow(4, 4),
		i386FrameRow(4, 8, compile.FrameSave{Register: 5, Offset: -8}),
		i386FrameRow(5, 8, compile.FrameSave{Register: 5, Offset: -8}),
		i386FrameRow(5, 8, compile.FrameSave{Register: 5, Offset: -8}, compile.FrameSave{Register: 6, Offset: -12}),
		i386FrameRow(5, 8, compile.FrameSave{Register: 5, Offset: -8}, compile.FrameSave{Register: 6, Offset: -12}, compile.FrameSave{Register: 7, Offset: -16}),
		i386FrameRow(4, 4),
	}, 0, 1, 3, 4, 5, len(code)-1)...)
}

// fltRoundsAMD64Frame is the table of the amd64 FLT_ROUNDS reader, whose
// one stack use is a sub rsp, 8 and the matching add rsp, 8.
func fltRoundsAMD64Frame(code []byte) objectFrame {
	release := bytes.Index(code, []byte{0x48, 0x83, 0xc4, 0x08})
	if release < 0 || !bytes.HasPrefix(code, []byte{0x48, 0x83, 0xec, 0x08}) {
		return objectFrame{reason: "FLT_ROUNDS reader of an unknown shape"}
	}
	return handFrame("amd64", len(code), withOffsets([]compile.FrameRow{amd64FrameRow(0), amd64FrameRow(8), amd64FrameRow(0)}, 0, 4, release+4)...)
}

// longDoubleAMD64Frame is the table of a c:x87 helper of
// longDoubleAMD64Operation. Most keep the stack pointer where the caller left
// it; four push and pop, and their rows are the byte offsets after those
// instructions (the shapes are fixed in longDoubleAMD64Cast).
func longDoubleAMD64Frame(op longDoubleOperation, code []byte) objectFrame {
	if op.operator == "cast" {
		switch {
		case op.from.IsInteger() && op.to.IsLongDouble() && op.from.Size() == 4 && op.from.Unsigned:
			// mov eax, [rsi]; push rax; fild; add rsp, 8; fstp ...
			return handFrame("amd64", len(code), withOffsets([]compile.FrameRow{amd64FrameRow(0), amd64FrameRow(8), amd64FrameRow(0)}, 0, 3, 10)...)
		case op.from.IsInteger() && op.to.IsLongDouble() && op.from.Size() == 8 && op.from.Unsigned:
			// ...; push rax; push rdx; fild; ...; add rsp, 16
			return handFrame("amd64", len(code), withOffsets([]compile.FrameRow{amd64FrameRow(0), amd64FrameRow(8), amd64FrameRow(16), amd64FrameRow(0)}, 0, 13, 14, 27)...)
		case op.from.IsLongDouble() && op.to.IsInteger() && op.to.Size() == 4 && op.to.Unsigned:
			// fldt; sub rsp, 8; ...; add rsp, 8; ret
			return handFrame("amd64", len(code), withOffsets([]compile.FrameRow{amd64FrameRow(0), amd64FrameRow(8), amd64FrameRow(0)}, 0, 6, len(code)-1)...)
		case op.from.IsLongDouble() && op.to.IsInteger() && op.to.Size() == 8 && op.to.Unsigned:
			// movabs; push rax at 10; the 2^63 branch and the direct one each add rsp, 8 and ret
			return handFrame("amd64", len(code), withOffsets([]compile.FrameRow{amd64FrameRow(0), amd64FrameRow(8), amd64FrameRow(0), amd64FrameRow(8), amd64FrameRow(0)}, 0, 11, 40, 41, 47)...)
		}
	}
	return leafFrame("amd64", len(code))
}
