package nyancc

import (
	"debug/elf"
	"encoding/binary"
	"fmt"
	"slices"

	"github.com/moriyoshi/nyanjit/compile"
)

// Call frame information (.eh_frame) of ELF objects. Every function that
// nyancc emits as machine code gets one FDE built from the frame table of its
// NyanJIT unit (compile.Unit.FrameTable) or, for the few functions whose bytes
// nyancc writes itself, from a table written next to the bytes
// (eh_frame_stubs.go). libgcc's unwinder (_Unwind_Backtrace, backtrace),
// gdb and perf then walk through the frames of generated code.
// docs/IMPLEMENTATION_DEFINED.md, ".eh_frame", lists what is covered.

// objectFrame is the call frame table of one function of an object, or the
// reason it has none: the function then has no FDE, and an unwinder that
// reaches it stops.
type objectFrame struct {
	table  *compile.FrameTable
	reason string
}

// unitFrame is the table of a compiled unit. A Go-managed unit and a 386 unit
// that keeps callee-saved registers in its workspace have none
// (compile.ErrUnsupported).
func unitFrame(u *compile.Unit) objectFrame {
	table, err := u.FrameTable()
	if err != nil {
		return objectFrame{reason: err.Error()}
	}
	return objectFrame{table: &table}
}

// elfFrame is one function with a table: its place in an object section.
type elfFrame struct {
	name    string
	section int
	offset  uint64
	size    int
	table   compile.FrameTable
}

// ehFrameObserver, when set (tests), is told of every function an object
// with call frame information gets or lacks an FDE for. table is nil, and
// reason the cause, for a function without one.
var ehFrameObserver func(name, reason string, table *compile.FrameTable)

func (e *elfObject) addFrame(name string, section int, offset uint64, size int, frame objectFrame) {
	if !e.ehFrame {
		return
	}
	if ehFrameObserver != nil {
		ehFrameObserver(name, frame.reason, frame.table)
	}
	if frame.table == nil {
		return
	}
	e.frames = append(e.frames, elfFrame{name, section, offset, size, *frame.table})
}

// The DWARF call frame instructions .eh_frame uses.
const (
	dwCFAAdvanceLoc        = 0x40
	dwCFAOffset            = 0x80
	dwCFARestore           = 0xc0
	dwCFANop               = 0x00
	dwCFAAdvanceLoc1       = 0x02
	dwCFAAdvanceLoc2       = 0x03
	dwCFAAdvanceLoc4       = 0x04
	dwCFAOffsetExtended    = 0x05
	dwCFARestoreExtended   = 0x06
	dwCFAUndefined         = 0x07
	dwCFADefCFA            = 0x0c
	dwCFADefCFAOffset      = 0x0e
	dwCFAOffsetExtendedSF  = 0x11
	dwEHPEPCRelSData4      = 0x1b
	ehFrameCIEAugmentation = "zR"
)

// ehTarget is what differs between the targets: the factors of the offsets
// and locations, and the state at the entry that the CIE's initial
// instructions describe.
type ehTarget struct {
	codeAlign    int
	dataAlign    int
	returnColumn uint16
	entry        compile.FrameRow
	reloc        uint32
	wordAlign    int
}

func (e *elfObject) ehTarget() (ehTarget, error) {
	switch e.machine {
	case elf.EM_X86_64:
		return ehTarget{1, -8, 16, compile.FrameRow{CFARegister: 7, CFAOffset: 8, Saved: []compile.FrameSave{{Register: 16, Offset: -8}}}, uint32(elf.R_X86_64_PC32), 8}, nil
	case elf.EM_AARCH64:
		return ehTarget{4, -8, 30, compile.FrameRow{CFARegister: 31}, uint32(elf.R_AARCH64_PREL32), 8}, nil
	case elf.EM_386:
		return ehTarget{1, -4, 8, compile.FrameRow{CFARegister: 4, CFAOffset: 4, Saved: []compile.FrameSave{{Register: 8, Offset: -4}}}, uint32(elf.R_386_PC32), 4}, nil
	}
	return ehTarget{}, fmt.Errorf("call frame information is unsupported on %s", e.machine)
}

// sectionSymbol returns the key of the STT_SECTION symbol of a section, which
// the FDEs' relocations name: a function can be global and interposable,
// the section is not.
func (e *elfObject) sectionSymbol(section int) string {
	key := fmt.Sprintf("$section$%d", section)
	for _, s := range e.symbols {
		if s.section && s.name == key {
			return key
		}
	}
	e.symbols = append(e.symbols, elfSymbol{name: key, section: true,
		entry: elf.Sym64{Info: elf.ST_INFO(elf.STB_LOCAL, elf.STT_SECTION), Shndx: uint16(section)}})
	return key
}

// buildEHFrame writes .eh_frame and its relocations from e.frames: one CIE
// and an FDE per function. The section stays empty (and out of the file)
// when there is no function.
func (e *elfObject) buildEHFrame() error {
	if !e.ehFrame || len(e.frames) == 0 {
		return nil
	}
	target, err := e.ehTarget()
	if err != nil {
		return err
	}
	var out []byte
	pad := func() {
		for len(out)%target.wordAlign != 0 {
			out = append(out, dwCFANop)
		}
	}
	// The CIE: version 1, "zR", the factors, the return column, the FDE
	// pointer encoding and the entry state.
	cie := []byte{1}
	cie = append(cie, ehFrameCIEAugmentation...)
	cie = append(cie, 0)
	cie = appendULEB(cie, uint64(target.codeAlign))
	cie = appendSLEB(cie, int64(target.dataAlign))
	if target.returnColumn > 255 {
		return fmt.Errorf("return address column %d does not fit a version 1 CIE", target.returnColumn)
	}
	cie = append(cie, byte(target.returnColumn))
	cie = appendULEB(cie, 1) // augmentation data length
	cie = append(cie, dwEHPEPCRelSData4)
	enc := ehEncoder{target: target}
	initial, err := enc.restate(compile.FrameRow{}, target.entry, false)
	if err != nil {
		return err
	}
	cie = append(cie, initial...)
	out = binary.LittleEndian.AppendUint32(out, 0) // length, patched below
	out = binary.LittleEndian.AppendUint32(out, 0) // CIE id
	out = append(out, cie...)
	pad()
	binary.LittleEndian.PutUint32(out, uint32(len(out)-4))

	relocs := &e.sections[elfRelaEHFrame].relocs
	for _, frame := range e.frames {
		table := frame.table
		if table.ReturnColumn != target.returnColumn {
			return fmt.Errorf("frame table of %s: return column %d, want %d", frame.name, table.ReturnColumn, target.returnColumn)
		}
		if table.CodeBytes <= 0 || table.CodeBytes > frame.size {
			return fmt.Errorf("frame table of %s: %d code bytes in a function of %d", frame.name, table.CodeBytes, frame.size)
		}
		instructions, err := enc.fde(table)
		if err != nil {
			return fmt.Errorf("frame table of %s: %w", frame.name, err)
		}
		start := len(out)
		out = binary.LittleEndian.AppendUint32(out, 0)               // length, patched below
		out = binary.LittleEndian.AppendUint32(out, uint32(start+4)) // CIE pointer: the CIE is at 0
		symbol := e.sectionSymbol(frame.section)
		*relocs = append(*relocs, elfRelocation{uint64(len(out)), symbol, target.reloc, int64(frame.offset)})
		out = binary.LittleEndian.AppendUint32(out, 0) // pc_begin, relocated
		out = binary.LittleEndian.AppendUint32(out, uint32(table.CodeBytes))
		out = appendULEB(out, 0) // augmentation data length
		out = append(out, instructions...)
		pad()
		binary.LittleEndian.PutUint32(out[start:], uint32(len(out)-start-4))
	}
	// No zero terminator: an object's .eh_frame ends at the end of the
	// section, as GCC's does. The linker keeps one in the middle of the
	// merged section (the unwinders and readelf stop there), and crtend.o
	// supplies the terminator of a linked image.
	s := &e.sections[elfEHFrame]
	s.bytes = out
	s.header.Size = uint64(len(out))
	return nil
}

// ehEncoder turns frame rows into call frame instructions.
type ehEncoder struct {
	target ehTarget
}

func (w ehEncoder) fde(table compile.FrameTable) ([]byte, error) {
	var out []byte
	prev := w.target.entry
	offset := 0
	// last is the state of the last defined row: DW_CFA_undefined changes
	// only the return address rule, the CFA and the saves stay.
	last := prev
	undefined := false
	for i, row := range table.Rows {
		if i == 0 && row.Offset != 0 || i > 0 && row.Offset <= table.Rows[i-1].Offset || row.Offset >= table.CodeBytes {
			return nil, fmt.Errorf("row %d at offset %d is out of order or range", i, row.Offset)
		}
		if row.Offset != offset {
			delta := row.Offset - offset
			if delta%w.target.codeAlign != 0 {
				return nil, fmt.Errorf("row at offset %d is not a multiple of %d", row.Offset, w.target.codeAlign)
			}
			out = w.advance(out, delta/w.target.codeAlign)
			offset = row.Offset
		}
		switch {
		case row.Undefined:
			if !undefined {
				out = append(out, dwCFAUndefined)
				out = appendULEB(out, uint64(w.target.returnColumn))
			}
			undefined = true
		default:
			change, err := w.restate(last, row, undefined)
			if err != nil {
				return nil, err
			}
			out = append(out, change...)
			last, undefined = row, false
		}
	}
	return out, nil
}

func (w ehEncoder) advance(out []byte, delta int) []byte {
	switch {
	case delta < 0x40:
		return append(out, dwCFAAdvanceLoc|byte(delta))
	case delta < 0x100:
		return append(out, dwCFAAdvanceLoc1, byte(delta))
	case delta < 0x10000:
		return binary.LittleEndian.AppendUint16(append(out, dwCFAAdvanceLoc2), uint16(delta))
	}
	return binary.LittleEndian.AppendUint32(append(out, dwCFAAdvanceLoc4), uint32(delta))
}

// restate is the instructions that take the state prev to next. When
// afterUndefined the return address rule is unspecified in the decoder, and
// next's is restated even where it equals prev's.
func (w ehEncoder) restate(prev, next compile.FrameRow, afterUndefined bool) ([]byte, error) {
	var out []byte
	switch {
	case next.CFARegister != prev.CFARegister:
		out = append(out, dwCFADefCFA)
		out = appendULEB(out, uint64(next.CFARegister))
		out = appendULEB(out, uint64(next.CFAOffset))
	case next.CFAOffset != prev.CFAOffset:
		out = append(out, dwCFADefCFAOffset)
		out = appendULEB(out, uint64(next.CFAOffset))
	}
	if next.CFAOffset < 0 {
		return nil, fmt.Errorf("negative CFA offset %d", next.CFAOffset)
	}
	ra := w.target.returnColumn
	find := func(saves []compile.FrameSave, reg uint16) (int, bool) {
		for _, s := range saves {
			if s.Register == reg {
				return s.Offset, true
			}
		}
		return 0, false
	}
	for _, s := range next.Saved {
		if old, ok := find(prev.Saved, s.Register); ok && old == s.Offset && !(afterUndefined && s.Register == ra) {
			continue
		}
		var err error
		if out, err = w.save(out, s); err != nil {
			return nil, err
		}
	}
	for _, s := range prev.Saved {
		if _, ok := find(next.Saved, s.Register); ok {
			continue
		}
		out = w.restore(out, s.Register)
	}
	if afterUndefined {
		if _, ok := find(next.Saved, ra); !ok {
			if _, was := find(prev.Saved, ra); !was {
				out = w.restore(out, ra)
			}
		}
	}
	return out, nil
}

func (w ehEncoder) save(out []byte, s compile.FrameSave) ([]byte, error) {
	if s.Offset%w.target.dataAlign != 0 {
		return nil, fmt.Errorf("save of register %d at CFA%+d is not a multiple of %d", s.Register, s.Offset, w.target.dataAlign)
	}
	factor := s.Offset / w.target.dataAlign
	switch {
	case factor >= 0 && s.Register < 64:
		out = append(out, dwCFAOffset|byte(s.Register))
		return appendULEB(out, uint64(factor)), nil
	case factor >= 0:
		out = append(out, dwCFAOffsetExtended)
		out = appendULEB(out, uint64(s.Register))
		return appendULEB(out, uint64(factor)), nil
	}
	// Above the CFA: the factor is negative.
	out = append(out, dwCFAOffsetExtendedSF)
	out = appendULEB(out, uint64(s.Register))
	return appendSLEB(out, int64(factor)), nil
}

func (w ehEncoder) restore(out []byte, reg uint16) []byte {
	if reg < 64 {
		return append(out, dwCFARestore|byte(reg))
	}
	out = append(out, dwCFARestoreExtended)
	return appendULEB(out, uint64(reg))
}

func appendULEB(out []byte, v uint64) []byte {
	for {
		b := byte(v & 0x7f)
		v >>= 7
		if v == 0 {
			return append(out, b)
		}
		out = append(out, b|0x80)
	}
}

func appendSLEB(out []byte, v int64) []byte {
	for {
		b := byte(v & 0x7f)
		v >>= 7
		if v == 0 && b&0x40 == 0 || v == -1 && b&0x40 != 0 {
			return append(out, b)
		}
		out = append(out, b|0x80)
	}
}

// handFrame is a hand-written table: it checks the order of the rows.
func handFrame(arch string, codeBytes int, rows ...compile.FrameRow) objectFrame {
	column := map[string]uint16{"amd64": 16, "arm64": 30, "386": 8}[arch]
	if len(rows) == 0 || rows[0].Offset != 0 || !slices.IsSortedFunc(rows, func(a, b compile.FrameRow) int { return a.Offset - b.Offset }) {
		panic("nyancc: malformed hand-written frame table")
	}
	return objectFrame{table: &compile.FrameTable{CodeBytes: codeBytes, ReturnColumn: column, Rows: rows}}
}
