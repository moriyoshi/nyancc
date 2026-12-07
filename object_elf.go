package nyancc

import (
	"debug/elf"
	"encoding/binary"
	"fmt"

	"github.com/moriyoshi/nyanjit/backend/machine"
	"github.com/nyanjit/nyancc/internal/frontend"
)

const (
	elfNull = iota
	elfText
	elfData
	elfBSS
	elfTData
	elfTBSS
	elfSlots
	elfRodata
	// elfChain holds the function bodies of a program that uses unwinding. Its
	// name is a C identifier, so the linker defines __start_nyancc_text and
	// __stop_nyancc_text for it (library/unwind.c).
	elfChain
	elfRelaText
	elfRelaData
	elfRelaTData
	elfRelaSlots
	elfRelaRodata
	elfRelaChain
	elfSymtab
	elfStrtab
	elfShstrtab
	elfGNUStack
	// The call frame information goes last, so an object without it has the
	// section list of one made before it existed (-fno-asynchronous-unwind-tables).
	elfEHFrame
	elfRelaEHFrame
	elfSectionCount
)

type elfRelocation struct {
	offset uint64
	symbol string
	typ    uint32
	addend int64
}

type elfSection struct {
	name   string
	header elf.Section64
	bytes  []byte
	relocs []elfRelocation
}

type elfSymbol struct {
	name  string
	entry elf.Sym64
	// alias: an extra name for a library function (interposeAliases); it is
	// dropped when the object defines the name itself.
	alias bool
	// section: a STT_SECTION symbol (nameless in the file); name is only its
	// key for relocations.
	section bool
}

type elfObject struct {
	machine          elf.Machine
	sections         [elfSectionCount]elfSection
	symbols          []elfSymbol
	libraryFunctions map[string]bool
	// weakImports are libc functions the bundled library calls only when they
	// are linked (an object that uses the unwind chain must still link with
	// no libc); strongImports are the names the program refers to as
	// they are, which keep the reference strong.
	weakImports, strongImports map[string]bool
	// absoluteRodata: the object is only linked statically and not as a PIE
	// (the freestanding executable), so read-only data holding addresses can
	// stay in .rodata instead of .data.rel.ro.
	absoluteRodata bool
	// class32 selects ELFCLASS32 with REL sections and implicit addends (386).
	// The objects are not position independent: code refers to symbols with
	// R_386_32 immediates and data holds R_386_32 words (docs/PLAN-386.md, D6).
	class32 bool
	// frames are the call frame tables of the functions added with
	// addTextIn; ehFrame turns them into .eh_frame (eh_frame.go).
	frames  []elfFrame
	ehFrame bool
}

// pointerBytes is the size of an address in the object.
func (e *elfObject) pointerBytes() int {
	if e.class32 {
		return 4
	}
	return 8
}

func newELFObject(arch string) (*elfObject, error) {
	var object elfObject
	switch arch {
	case "amd64":
		object.machine = elf.EM_X86_64
	case "arm64":
		object.machine = elf.EM_AARCH64
	case "386":
		object.machine = elf.EM_386
		object.class32 = true
	default:
		return nil, fmt.Errorf("ELF object output is unsupported on %s", arch)
	}
	section := func(name string, typ elf.SectionType, flags elf.SectionFlag, align uint64) elfSection {
		return elfSection{name: name, header: elf.Section64{Type: uint32(typ), Flags: uint64(flags), Addralign: align}}
	}
	s := &object.sections
	s[elfText] = section(".text", elf.SHT_PROGBITS, elf.SHF_ALLOC|elf.SHF_EXECINSTR, 16)
	s[elfData] = section(".data", elf.SHT_PROGBITS, elf.SHF_ALLOC|elf.SHF_WRITE, 1)
	s[elfBSS] = section(".bss", elf.SHT_NOBITS, elf.SHF_ALLOC|elf.SHF_WRITE, 1)
	s[elfTData] = section(".tdata", elf.SHT_PROGBITS, elf.SHF_ALLOC|elf.SHF_WRITE|elf.SHF_TLS, 1)
	s[elfTBSS] = section(".tbss", elf.SHT_NOBITS, elf.SHF_ALLOC|elf.SHF_WRITE|elf.SHF_TLS, 1)
	s[elfSlots] = section(".data.rel.ro", elf.SHT_PROGBITS, elf.SHF_ALLOC|elf.SHF_WRITE, uint64(object.pointerBytes()))
	s[elfRodata] = section(".rodata", elf.SHT_PROGBITS, elf.SHF_ALLOC, 1)
	s[elfChain] = section("nyancc_text", elf.SHT_PROGBITS, elf.SHF_ALLOC|elf.SHF_EXECINSTR, 16)
	for i, target := range []uint32{elfText, elfData, elfTData, elfSlots, elfRodata, elfChain} {
		r := &s[elfRelaText+i]
		if object.class32 {
			*r = section(".rel"+s[target].name, elf.SHT_REL, elf.SHF_INFO_LINK, 4)
			r.header.Entsize = uint64(binary.Size(elf.Rel32{}))
		} else {
			*r = section(".rela"+s[target].name, elf.SHT_RELA, elf.SHF_INFO_LINK, 8)
			r.header.Entsize = uint64(binary.Size(elf.Rela64{}))
		}
		r.header.Link = elfSymtab
		r.header.Info = target
	}
	s[elfSymtab] = section(".symtab", elf.SHT_SYMTAB, 0, uint64(object.pointerBytes()))
	s[elfSymtab].header.Link = elfStrtab
	if object.class32 {
		s[elfSymtab].header.Entsize = elf.Sym32Size
	} else {
		s[elfSymtab].header.Entsize = elf.Sym64Size
	}
	s[elfStrtab] = section(".strtab", elf.SHT_STRTAB, 0, 1)
	s[elfShstrtab] = section(".shstrtab", elf.SHT_STRTAB, 0, 1)
	s[elfGNUStack] = section(".note.GNU-stack", elf.SHT_PROGBITS, 0, 1)
	s[elfEHFrame] = section(".eh_frame", elf.SHT_PROGBITS, elf.SHF_ALLOC, uint64(object.pointerBytes()))
	r := &s[elfRelaEHFrame]
	if object.class32 {
		*r = section(".rel.eh_frame", elf.SHT_REL, elf.SHF_INFO_LINK, 4)
		r.header.Entsize = uint64(binary.Size(elf.Rel32{}))
	} else {
		*r = section(".rela.eh_frame", elf.SHT_RELA, elf.SHF_INFO_LINK, 8)
		r.header.Entsize = uint64(binary.Size(elf.Rela64{}))
	}
	r.header.Link = elfSymtab
	r.header.Info = elfEHFrame
	return &object, nil
}

func elfAligned(offset, align uint64) uint64 {
	return (offset + align - 1) &^ (align - 1)
}

func (e *elfObject) addSymbol(name string, typ elf.SymType, local bool, section uint16, offset, size uint64) {
	bind := elf.STB_GLOBAL
	visibility := elf.STV_DEFAULT
	if local {
		bind = elf.STB_LOCAL
	} else if e.libraryFunctions[name] {
		bind = elf.STB_WEAK
		visibility = elf.STV_HIDDEN
	}
	e.symbols = append(e.symbols, elfSymbol{name: name, entry: elf.Sym64{Info: elf.ST_INFO(bind, typ), Other: uint8(visibility), Shndx: section, Value: offset, Size: size}})
	if alias, ok := interposeAliases[name]; ok && !local && section != elfNull {
		e.symbols = append(e.symbols, elfSymbol{name: alias, entry: elf.Sym64{Info: elf.ST_INFO(elf.STB_WEAK, typ), Shndx: section, Value: offset, Size: size}, alias: true})
	}
}

func (e *elfObject) addData(section uint16, name string, local bool, data frontend.NativeDataObject) uint64 {
	s := &e.sections[section]
	align := uint64(data.Align)
	s.header.Addralign = max(s.header.Addralign, align)
	offset := elfAligned(s.header.Size, align)
	s.header.Size = offset + uint64(data.Size)
	if section != elfBSS && section != elfTBSS {
		s.bytes = append(s.bytes, make([]byte, int(s.header.Size)-len(s.bytes))...)
		copy(s.bytes[offset:], data.Contents)
	}
	typ := elf.STT_OBJECT
	if section == elfTData || section == elfTBSS {
		typ = elf.STT_TLS
	}
	e.addSymbol(name, typ, local, section, offset, uint64(data.Size))
	return offset
}

func (e *elfObject) addPointer(relSection int, offset uint64, symbol string, addend int64) {
	typ := uint32(elf.R_X86_64_64)
	switch e.machine {
	case elf.EM_AARCH64:
		typ = uint32(elf.R_AARCH64_ABS64)
	case elf.EM_386:
		typ = uint32(elf.R_386_32)
	}
	s := &e.sections[relSection]
	s.relocs = append(s.relocs, elfRelocation{offset, symbol, typ, addend})
}

// addTLSAccessor emits a C ABI function returning this thread's address of
// symbol. The general-dynamic models work even when a DSO is loaded after
// threads already exist.
func (e *elfObject) addTLSAccessor(name, symbol string, align int) error {
	base := elfAligned(uint64(len(e.sections[elfText].bytes)), uint64(align))
	var code []byte
	var relocs []elfRelocation
	switch e.machine {
	case elf.EM_X86_64:
		code = []byte{
			0x48, 0x83, 0xec, 0x08, // sub $8, %rsp
			0x66, 0x48, 0x8d, 0x3d, 0, 0, 0, 0, // lea symbol@tlsgd(%rip), %rdi
			0x66, 0x66, 0x48, 0xe8, 0, 0, 0, 0, // call __tls_get_addr@PLT
			0x48, 0x83, 0xc4, 0x08, 0xc3, // add $8, %rsp; ret
		}
		relocs = []elfRelocation{{base + 8, symbol, uint32(elf.R_X86_64_TLSGD), -4},
			{base + 16, "__tls_get_addr", uint32(elf.R_X86_64_PLT32), -4}}
	case elf.EM_AARCH64:
		words := []uint32{
			0xa9bf7bfd, // stp x29, x30, [sp, #-16]!
			0xd53bd041, // mrs x1, tpidr_el0
			0x910003fd, // mov x29, sp
			0x90000000, // adrp x0, :tlsdesc:symbol
			0xf9400002, // ldr x2, [x0, :tlsdesc_lo12:symbol]
			0x91000000, // add x0, x0, :tlsdesc_lo12:symbol
			0xd63f0040, // blr x2, :tlsdesc_call:symbol
			0x8b000020, // add x0, x1, x0
			0xa8c17bfd, // ldp x29, x30, [sp], #16
			0xd65f03c0, // ret
		}
		for _, word := range words {
			code = binary.LittleEndian.AppendUint32(code, word)
		}
		relocs = []elfRelocation{
			{base + 12, symbol, uint32(elf.R_AARCH64_TLSDESC_ADR_PAGE21), 0},
			{base + 16, symbol, uint32(elf.R_AARCH64_TLSDESC_LD64_LO12_NC), 0},
			{base + 20, symbol, uint32(elf.R_AARCH64_TLSDESC_ADD_LO12_NC), 0},
			{base + 24, symbol, uint32(elf.R_AARCH64_TLSDESC_CALL), 0},
		}
	case elf.EM_386:
		// Local-exec, which is what a non-PIE executable may use: the thread
		// pointer is the word at %gs:0, and symbol@ntpoff (R_386_TLS_LE) is
		// the symbol's offset from it, negative in the variant II layout.
		// (Static TLS only: an object linked into a shared library needs
		// the general-dynamic model, which this accessor does not give.)
		code = []byte{
			0x65, 0xa1, 0, 0, 0, 0, // mov %gs:0, %eax
			0x05, 0, 0, 0, 0, // add $symbol@ntpoff, %eax
			0xc3, // ret
		}
		relocs = []elfRelocation{{base + 7, symbol, uint32(elf.R_386_TLS_LE), 0}}
	default:
		return fmt.Errorf("unsupported ELF machine %s", e.machine)
	}
	if err := e.addText(name, true, code, align, nil, tlsAccessorFrame(map[elf.Machine]string{elf.EM_X86_64: "amd64", elf.EM_AARCH64: "arm64", elf.EM_386: "386"}[e.machine], code)); err != nil {
		return err
	}
	e.sections[elfRelaText].relocs = append(e.sections[elfRelaText].relocs, relocs...)
	return nil
}

func (e *elfObject) addText(name string, local bool, code []byte, align int, relocs []machine.Relocation, frame objectFrame) error {
	return e.addTextIn(elfText, name, local, code, align, relocs, frame)
}

// addTextIn appends a function to .text or to the section of chain code.
func (e *elfObject) addTextIn(section int, name string, local bool, code []byte, align int, relocs []machine.Relocation, frame objectFrame) error {
	s := &e.sections[section]
	s.header.Addralign = max(s.header.Addralign, uint64(align))
	base := elfAligned(uint64(len(s.bytes)), uint64(align))
	links := &e.sections[elfRelaText].relocs
	if section == elfChain {
		links = &e.sections[elfRelaChain].relocs
	}
	for _, r := range relocs {
		from := base + uint64(r.Offset)
		if r.Offset < 0 || r.Offset >= len(code) {
			return fmt.Errorf("invalid relocation offset in %q", name)
		}
		patch := code[r.Offset:]
		// Replace NyanJIT's fixed-size absolute symbol load with a GOT load.
		// Keep every instruction after the patch at its original offset, so
		// branch displacements and literal references remain valid.
		switch r.Encoding {
		case machine.RelocAMD64Immediate:
			if e.machine != elf.EM_X86_64 || len(patch) < 10 || patch[0]&^byte(1) != 0x48 || patch[1]&0xf8 != 0xb8 {
				return fmt.Errorf("invalid AMD64 symbol load in %q", name)
			}
			rex := byte(0x48) | (patch[0]&1)<<2
			modrm := byte(0x05) | (patch[1]&7)<<3
			copy(patch, []byte{rex, 0x8b, modrm, 0, 0, 0, 0, 0x0f, 0x1f, 0x00})
			*links = append(*links, elfRelocation{from + 3, r.Symbol, uint32(elf.R_X86_64_GOTPCREL), -4})
		case machine.RelocARM64WideMoves:
			if e.machine != elf.EM_AARCH64 || len(patch) < 16 {
				return fmt.Errorf("invalid AArch64 symbol load in %q", name)
			}
			reg := binary.LittleEndian.Uint32(patch) & 31
			binary.LittleEndian.PutUint32(patch, 0x90000000|reg) // adrp Rd, :got:symbol
			binary.LittleEndian.PutUint32(patch[4:], 0xf9400000|reg<<5|reg)
			binary.LittleEndian.PutUint32(patch[8:], 0xd503201f)
			binary.LittleEndian.PutUint32(patch[12:], 0xd503201f)
			*links = append(*links, elfRelocation{from, r.Symbol, uint32(elf.R_AARCH64_ADR_GOT_PAGE), 0},
				elfRelocation{from + 4, r.Symbol, uint32(elf.R_AARCH64_LD64_GOT_LO12_NC), 0})
		case machine.Reloc386Immediate, machine.Reloc386WideImmediate, machine.Reloc386Literal:
			// Non-PIC: the immediate holds the address itself. REL
			// relocations carry the addend in the field (file writes it back
			// from the bytes), so a symbol load starts from zero.
			if e.machine != elf.EM_386 {
				return fmt.Errorf("invalid 386 symbol load in %q", name)
			}
			if err := e.relocate386(links, name, from, patch, r); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported code relocation encoding %d in %q", r.Encoding, name)
		}
	}
	s.bytes = append(s.bytes, make([]byte, int(base)-len(s.bytes))...)
	s.bytes = append(s.bytes, code...)
	e.addSymbol(name, elf.STT_FUNC, local, uint16(section), base, uint64(len(code)))
	e.addFrame(name, section, base, len(code), frame)
	return nil
}

// relocate386 records the R_386_32 relocation for one symbol or code-base
// load of 386 code, and zeroes the field a symbol load leaves for the
// linker to fill in. Offsets are within the function; from is the offset of
// the function's first byte in its section plus the relocation's offset.
func (e *elfObject) relocate386(links *[]elfRelocation, function string, from uint64, patch []byte, r machine.Relocation) error {
	typ := uint32(elf.R_386_32)
	switch r.Encoding {
	case machine.Reloc386Immediate:
		if len(patch) < 5 || patch[0]&0xf8 != 0xb8 {
			return fmt.Errorf("invalid 386 symbol load in %q", function)
		}
		clear(patch[1:5])
		*links = append(*links, elfRelocation{from + 1, r.Symbol, typ, 0})
	case machine.Reloc386WideImmediate:
		// A 64-bit symbol value: the low word is the address, the high word
		// zero (the 32-bit address space).
		if len(patch) < 10 || patch[0]&0xf8 != 0xb8 || patch[5]&0xf8 != 0xb8 {
			return fmt.Errorf("invalid 386 wide symbol load in %q", function)
		}
		clear(patch[1:5])
		clear(patch[6:10])
		*links = append(*links, elfRelocation{from + 1, r.Symbol, typ, 0})
	case machine.Reloc386Literal:
		// The code was linked at base 0, so the field already holds the
		// offset in the function: the implicit addend of a relocation
		// against the function itself.
		field := uint64(4)
		if patch[0]&0xf8 == 0xb8 {
			field = 1
		}
		if uint64(len(patch)) < field+4 {
			return fmt.Errorf("invalid 386 literal reference in %q", function)
		}
		*links = append(*links, elfRelocation{from + field, function, typ, 0})
	}
	return nil
}

func appendELF[T elf.Sym64 | elf.Rela64 | elf.Header64 | elf.Section64 | elf.Sym32 | elf.Rel32 | elf.Header32 | elf.Section32](dst []byte, value T) []byte {
	// These fixed-width ELF records always permit binary encoding.
	encoded, err := binary.Append(dst, binary.LittleEndian, value)
	if err != nil {
		panic(err)
	}
	return encoded
}

// symbolSize is the size of one symbol table entry.
func (e *elfObject) symbolSize() int {
	if e.class32 {
		return elf.Sym32Size
	}
	return elf.Sym64Size
}

func (e *elfObject) appendSymbolEntry(dst []byte, s elf.Sym64) []byte {
	if !e.class32 {
		return appendELF(dst, s)
	}
	return appendELF(dst, elf.Sym32{Name: s.Name, Value: uint32(s.Value), Size: uint32(s.Size), Info: s.Info, Other: s.Other, Shndx: s.Shndx})
}

// appendRelocation appends one relocation entry. REL entries have no addend:
// it goes into the relocated bytes, which the caller owns (see file).
func (e *elfObject) appendRelocation(dst []byte, target *elfSection, offset uint64, index, typ uint32, addend int64) ([]byte, error) {
	if !e.class32 {
		return appendELF(dst, elf.Rela64{Off: offset, Info: elf.R_INFO(index, typ), Addend: addend}), nil
	}
	if offset+4 > uint64(len(target.bytes)) {
		return nil, fmt.Errorf("relocation offset %d is outside %s", offset, target.name)
	}
	field := target.bytes[offset:]
	binary.LittleEndian.PutUint32(field, binary.LittleEndian.Uint32(field)+uint32(addend))
	return appendELF(dst, elf.Rel32{Off: uint32(offset), Info: elf.R_INFO32(index, typ)}), nil
}

func (e *elfObject) file() ([]byte, error) {
	if err := e.buildEHFrame(); err != nil {
		return nil, err
	}
	indices := make(map[string]uint32, len(e.symbols))
	// An object without call frame information ends before its sections.
	count := elfSectionCount
	if len(e.sections[elfEHFrame].bytes) == 0 {
		count = elfEHFrame
	}
	sections := e.sections[:count]
	symtab := &sections[elfSymtab]
	strtab := &sections[elfStrtab].bytes
	*strtab = []byte{0}
	symtab.bytes = e.appendSymbolEntry(nil, elf.Sym64{})
	own := make(map[string]bool, len(e.symbols))
	for _, s := range e.symbols {
		if !s.alias {
			own[s.name] = true
		}
	}
	for i, s := range e.symbols {
		if s.entry.Shndx == elfNull && e.weakImports[s.name] && !e.strongImports[s.name] {
			e.symbols[i].entry.Info = elf.ST_INFO(elf.STB_WEAK, elf.ST_TYPE(s.entry.Info))
		}
	}
	for _, bind := range []elf.SymBind{elf.STB_LOCAL, elf.STB_GLOBAL, elf.STB_WEAK} {
		for _, s := range e.symbols {
			if elf.ST_BIND(s.entry.Info) != bind || s.alias && own[s.name] {
				continue
			}
			if _, duplicate := indices[s.name]; duplicate {
				return nil, fmt.Errorf("duplicate ELF symbol %q", s.name)
			}
			indices[s.name] = uint32(len(symtab.bytes) / e.symbolSize())
			if !s.section {
				s.entry.Name = uint32(len(*strtab))
				*strtab = append(append(*strtab, s.name...), 0)
			}
			symtab.bytes = e.appendSymbolEntry(symtab.bytes, s.entry)
		}
		if bind == elf.STB_LOCAL {
			symtab.header.Info = uint32(len(symtab.bytes) / e.symbolSize())
		}
	}
	for i := elfRelaText; i < len(sections); i++ {
		if i > elfRelaChain && i != elfRelaEHFrame {
			continue
		}
		s := &sections[i]
		for _, r := range s.relocs {
			index, ok := indices[r.symbol]
			if !ok {
				return nil, fmt.Errorf("missing ELF symbol %q", r.symbol)
			}
			var err error
			s.bytes, err = e.appendRelocation(s.bytes, &sections[s.header.Info], r.offset, index, r.typ, r.addend)
			if err != nil {
				return nil, err
			}
		}
	}
	shstrtab := &sections[elfShstrtab].bytes
	*shstrtab = []byte{0}
	for i := 1; i < len(sections); i++ {
		sections[i].header.Name = uint32(len(*shstrtab))
		*shstrtab = append(append(*shstrtab, sections[i].name...), 0)
	}
	headerSize := binary.Size(elf.Header64{})
	if e.class32 {
		headerSize = binary.Size(elf.Header32{})
	}
	output := make([]byte, headerSize)
	for i := 1; i < len(sections); i++ {
		s := &sections[i]
		s.header.Off = elfAligned(uint64(len(output)), s.header.Addralign)
		if s.header.Type != uint32(elf.SHT_NOBITS) {
			output = append(output, make([]byte, int(s.header.Off)-len(output))...)
			s.header.Size = uint64(len(s.bytes))
			output = append(output, s.bytes...)
		}
	}
	sectionOffset := elfAligned(uint64(len(output)), 8)
	output = append(output, make([]byte, int(sectionOffset)-len(output))...)
	for _, s := range sections {
		if e.class32 {
			h := s.header
			output = appendELF(output, elf.Section32{Name: h.Name, Type: h.Type, Flags: uint32(h.Flags), Off: uint32(h.Off), Size: uint32(h.Size),
				Link: h.Link, Info: h.Info, Addralign: uint32(h.Addralign), Entsize: uint32(h.Entsize)})
		} else {
			output = appendELF(output, s.header)
		}
	}
	if e.class32 {
		header := elf.Header32{
			Type: uint16(elf.ET_REL), Machine: uint16(e.machine), Version: uint32(elf.EV_CURRENT), Shoff: uint32(sectionOffset),
			Ehsize: uint16(headerSize), Shentsize: uint16(binary.Size(elf.Section32{})), Shnum: uint16(len(sections)), Shstrndx: elfShstrtab,
		}
		copy(header.Ident[:], elf.ELFMAG)
		header.Ident[elf.EI_CLASS] = byte(elf.ELFCLASS32)
		header.Ident[elf.EI_DATA] = byte(elf.ELFDATA2LSB)
		header.Ident[elf.EI_VERSION] = byte(elf.EV_CURRENT)
		appendELF(output[:0], header)
		return output, nil
	}
	header := elf.Header64{
		Type: uint16(elf.ET_REL), Machine: uint16(e.machine), Version: uint32(elf.EV_CURRENT), Shoff: sectionOffset,
		Ehsize: uint16(headerSize), Shentsize: uint16(binary.Size(elf.Section64{})), Shnum: uint16(len(sections)), Shstrndx: elfShstrtab,
	}
	copy(header.Ident[:], elf.ELFMAG)
	header.Ident[elf.EI_CLASS] = byte(elf.ELFCLASS64)
	header.Ident[elf.EI_DATA] = byte(elf.ELFDATA2LSB)
	header.Ident[elf.EI_VERSION] = byte(elf.EV_CURRENT)
	appendELF(output[:0], header)
	return output, nil
}
