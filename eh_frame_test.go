package nyancc

import (
	"debug/elf"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

// This file checks the .eh_frame the object writer emits against an
// independent reading of it: a decoder of the CIE and FDE records and of the
// call frame instructions, written from the DWARF specification (not from
// eh_frame.go), that rebuilds the rows of every FDE. Each must equal the table
// NyanJIT (or the hand-written code) supplied.

// decodedState is the machine state of the unwinder at one location.
type decodedState struct {
	cfaReg    uint64
	cfaOffset int64
	// rules: register -> offset from the CFA; the return column may be
	// undefined.
	rules     map[uint64]int64
	undefined map[uint64]bool
}

func (s decodedState) clone() decodedState {
	c := decodedState{cfaReg: s.cfaReg, cfaOffset: s.cfaOffset, rules: map[uint64]int64{}, undefined: map[uint64]bool{}}
	for k, v := range s.rules {
		c.rules[k] = v
	}
	for k, v := range s.undefined {
		c.undefined[k] = v
	}
	return c
}

type decodedFDE struct {
	section int    // section index of the function
	start   uint64 // offset of the function in its section
	length  uint64
	rows    []compile.FrameRow
	// rowsAt: location -> state, in order, as the program produced them.
}

type decodedCIE struct {
	codeAlign    uint64
	dataAlign    int64
	returnColumn uint64
	augmentation string
	pointerEnc   byte
	initial      []byte
}

type ehReader struct {
	b   []byte
	pos int
}

func (r *ehReader) u8() byte    { v := r.b[r.pos]; r.pos++; return v }
func (r *ehReader) u16() uint16 { v := binary.LittleEndian.Uint16(r.b[r.pos:]); r.pos += 2; return v }
func (r *ehReader) u32() uint32 { v := binary.LittleEndian.Uint32(r.b[r.pos:]); r.pos += 4; return v }
func (r *ehReader) uleb() uint64 {
	var v uint64
	for shift := 0; ; shift += 7 {
		b := r.u8()
		v |= uint64(b&0x7f) << shift
		if b&0x80 == 0 {
			return v
		}
	}
}
func (r *ehReader) sleb() int64 {
	var v int64
	shift := 0
	for {
		b := r.u8()
		v |= int64(b&0x7f) << shift
		shift += 7
		if b&0x80 == 0 {
			if b&0x40 != 0 {
				v |= -1 << shift
			}
			return v
		}
	}
}

// runCFA executes instructions at the location *loc, calling emit(loc, state)
// whenever the location moves (with the state before) and at the end.
func runCFA(code []byte, cie decodedCIE, initial decodedState, state *decodedState, loc *uint64, emit func(loc uint64, s decodedState)) error {
	r := &ehReader{b: code}
	for r.pos < len(code) {
		op := r.u8()
		switch {
		case op>>6 == 1: // advance_loc
			emit(*loc, state.clone())
			*loc += uint64(op&0x3f) * cie.codeAlign
		case op>>6 == 2: // offset
			state.rules[uint64(op&0x3f)] = int64(r.uleb()) * cie.dataAlign
			delete(state.undefined, uint64(op&0x3f))
		case op>>6 == 3: // restore
			reg := uint64(op & 0x3f)
			restoreRule(state, initial, reg)
		default:
			switch op {
			case 0x00: // nop
			case 0x02:
				emit(*loc, state.clone())
				*loc += uint64(r.u8()) * cie.codeAlign
			case 0x03:
				emit(*loc, state.clone())
				*loc += uint64(r.u16()) * cie.codeAlign
			case 0x04:
				emit(*loc, state.clone())
				*loc += uint64(r.u32()) * cie.codeAlign
			case 0x05: // offset_extended
				reg := r.uleb()
				state.rules[reg] = int64(r.uleb()) * cie.dataAlign
				delete(state.undefined, reg)
			case 0x06: // restore_extended
				restoreRule(state, initial, r.uleb())
			case 0x07: // undefined
				reg := r.uleb()
				state.undefined[reg] = true
				delete(state.rules, reg)
			case 0x0c: // def_cfa
				state.cfaReg = r.uleb()
				state.cfaOffset = int64(r.uleb())
			case 0x0d: // def_cfa_register
				state.cfaReg = r.uleb()
			case 0x0e: // def_cfa_offset
				state.cfaOffset = int64(r.uleb())
			case 0x11: // offset_extended_sf
				reg := r.uleb()
				state.rules[reg] = r.sleb() * cie.dataAlign
				delete(state.undefined, reg)
			default:
				return fmt.Errorf("unhandled call frame instruction %#x", op)
			}
		}
	}
	return nil
}

func restoreRule(state *decodedState, initial decodedState, reg uint64) {
	delete(state.rules, reg)
	delete(state.undefined, reg)
	if off, ok := initial.rules[reg]; ok {
		state.rules[reg] = off
	}
	if initial.undefined[reg] {
		state.undefined[reg] = true
	}
}

// stateRow converts a decoded state to the FrameRow form.
func stateRow(offset uint64, s decodedState, returnColumn uint64) compile.FrameRow {
	if s.undefined[returnColumn] {
		return compile.FrameRow{Offset: int(offset), Undefined: true}
	}
	row := compile.FrameRow{Offset: int(offset), CFARegister: uint16(s.cfaReg), CFAOffset: int(s.cfaOffset)}
	regs := make([]uint64, 0, len(s.rules))
	for reg := range s.rules {
		regs = append(regs, reg)
	}
	slices.Sort(regs)
	for _, reg := range regs {
		row.Saved = append(row.Saved, compile.FrameSave{Register: uint16(reg), Offset: int(s.rules[reg])})
	}
	return row
}

func decodeEHFrame(t testing.TB, image []byte) (cie decodedCIE, fdes []decodedFDE, ok bool) {
	t.Helper()
	file, err := elf.NewFile(bytesReader(image))
	if err != nil {
		t.Fatal(err)
	}
	sec := file.Section(".eh_frame")
	if sec == nil {
		return cie, nil, false
	}
	if sec.Type != elf.SHT_PROGBITS || sec.Flags&elf.SHF_ALLOC == 0 || sec.Flags&(elf.SHF_WRITE|elf.SHF_EXECINSTR) != 0 {
		t.Errorf(".eh_frame type %v flags %v", sec.Type, sec.Flags)
	}
	wantAlign := uint64(8)
	if file.Class == elf.ELFCLASS32 {
		wantAlign = 4
	}
	if sec.Addralign != wantAlign {
		t.Errorf(".eh_frame alignment %d, want %d", sec.Addralign, wantAlign)
	}
	data, err := sec.Data()
	if err != nil {
		t.Fatal(err)
	}
	// Relocations: offset in .eh_frame -> (section index, addend).
	type target struct {
		section int
		addend  int64
	}
	reloc := map[uint64]target{}
	symbols, err := file.Symbols()
	if err != nil {
		t.Fatal(err)
	}
	wantType := map[elf.Machine]uint32{elf.EM_X86_64: uint32(elf.R_X86_64_PC32), elf.EM_AARCH64: uint32(elf.R_AARCH64_PREL32), elf.EM_386: uint32(elf.R_386_PC32)}[file.Machine]
	if file.Class == elf.ELFCLASS64 {
		rs := file.Section(".rela.eh_frame")
		if rs == nil || rs.Type != elf.SHT_RELA || rs.Flags&elf.SHF_INFO_LINK == 0 || rs.Info != uint32(indexOfSection(file, sec)) {
			t.Fatalf(".rela.eh_frame missing or malformed: %+v", rs)
		}
		rd, _ := rs.Data()
		for i := 0; i+24 <= len(rd); i += 24 {
			off := binary.LittleEndian.Uint64(rd[i:])
			info := binary.LittleEndian.Uint64(rd[i+8:])
			addend := int64(binary.LittleEndian.Uint64(rd[i+16:]))
			if uint32(info) != wantType {
				t.Errorf("eh_frame relocation type %d, want %d", uint32(info), wantType)
			}
			sym := symbols[int(info>>32)-1]
			if elf.ST_TYPE(sym.Info) != elf.STT_SECTION {
				t.Errorf("eh_frame relocation against %q, not a section symbol", sym.Name)
			}
			reloc[off] = target{int(sym.Section), addend + int64(sym.Value)}
		}
	} else {
		rs := file.Section(".rel.eh_frame")
		if rs == nil || rs.Type != elf.SHT_REL || rs.Info != uint32(indexOfSection(file, sec)) {
			t.Fatalf(".rel.eh_frame missing or malformed: %+v", rs)
		}
		rd, _ := rs.Data()
		for i := 0; i+8 <= len(rd); i += 8 {
			off := uint64(binary.LittleEndian.Uint32(rd[i:]))
			info := binary.LittleEndian.Uint32(rd[i+4:])
			if info&0xff != wantType {
				t.Errorf("eh_frame relocation type %d, want %d", info&0xff, wantType)
			}
			sym := symbols[int(info>>8)-1]
			if elf.ST_TYPE(sym.Info) != elf.STT_SECTION {
				t.Errorf("eh_frame relocation against %q, not a section symbol", sym.Name)
			}
			reloc[off] = target{int(sym.Section), int64(int32(binary.LittleEndian.Uint32(data[off:]))) + int64(sym.Value)}
		}
	}
	var initial decodedState
	pos := 0
	var cieAt = -1
	for pos < len(data) {
		r := &ehReader{b: data, pos: pos}
		length := int(r.u32())
		if length == 0 {
			t.Errorf("terminator inside an object's .eh_frame at %d", pos)
			break
		}
		body := r.pos
		end := body + length
		if end > len(data) || end%int(wantAlign) != 0 {
			t.Fatalf("entry at %d: length %d runs to %d of %d, or is not %d-aligned", pos, length, end, len(data), wantAlign)
		}
		id := r.u32()
		if id == 0 {
			if cieAt >= 0 {
				t.Fatalf("a second CIE at %d", pos)
			}
			cieAt = pos
			if r.u8() != 1 {
				t.Fatalf("CIE version")
			}
			start := r.pos
			for data[r.pos] != 0 {
				r.pos++
			}
			cie.augmentation = string(data[start:r.pos])
			r.pos++
			cie.codeAlign = r.uleb()
			cie.dataAlign = r.sleb()
			cie.returnColumn = uint64(r.u8())
			if cie.augmentation != "zR" {
				t.Fatalf("augmentation %q", cie.augmentation)
			}
			r.uleb() // augmentation data length
			cie.pointerEnc = r.u8()
			if cie.pointerEnc != 0x1b {
				t.Errorf("FDE pointer encoding %#x, want pcrel|sdata4", cie.pointerEnc)
			}
			cie.initial = data[r.pos:end]
			initial = decodedState{rules: map[uint64]int64{}, undefined: map[uint64]bool{}}
			loc := uint64(0)
			state := initial.clone()
			if err := runCFA(cie.initial, cie, initial, &state, &loc, func(uint64, decodedState) {}); err != nil {
				t.Fatal(err)
			}
			initial = state
		} else {
			if cieAt < 0 || int(id) != pos+4-cieAt {
				t.Fatalf("FDE at %d has CIE pointer %d", pos, id)
			}
			fieldAt := uint64(r.pos)
			begin := r.u32()
			tg, found := reloc[fieldAt]
			if !found {
				t.Fatalf("FDE at %d: pc_begin has no relocation", pos)
			}
			if file.Class == elf.ELFCLASS64 && begin != 0 {
				t.Errorf("FDE at %d: relocated field holds %#x", pos, begin)
			}
			length := uint64(r.u32())
			if aug := r.uleb(); aug != 0 {
				t.Fatalf("FDE augmentation length %d", aug)
			}
			f := decodedFDE{section: tg.section, start: uint64(tg.addend), length: length}
			state := initial.clone()
			loc := uint64(0)
			var states []decodedState
			var locs []uint64
			emit := func(l uint64, s decodedState) { locs = append(locs, l); states = append(states, s) }
			if err := runCFA(data[r.pos:end], cie, initial, &state, &loc, emit); err != nil {
				t.Fatal(err)
			}
			emit(loc, state)
			f.rows = rowsOf(locs, states, cie.returnColumn)
			fdes = append(fdes, f)
		}
		pos = end
	}
	return cie, fdes, true
}

// rowsOf turns the (location, state) pairs runCFA reported, the state in
// effect from the location on, into rows, merging neighbours with the same
// state.
func rowsOf(locs []uint64, states []decodedState, returnColumn uint64) []compile.FrameRow {
	var rows []compile.FrameRow
	for i, s := range states {
		row := stateRow(locs[i], s, returnColumn)
		if len(rows) != 0 && sameFrameState(rows[len(rows)-1], withOffset(row, rows[len(rows)-1].Offset)) {
			continue
		}
		rows = append(rows, row)
	}
	return rows
}

func withOffset(r compile.FrameRow, offset int) compile.FrameRow { r.Offset = offset; return r }

func namedRelocations(f *elf.File, s *elf.Section) []string {
	symbols, _ := f.Symbols()
	data, _ := s.Data()
	var out []string
	for i := 0; i+24 <= len(data); i += 24 {
		info := binary.LittleEndian.Uint64(data[i+8:])
		out = append(out, fmt.Sprintf("%d %d %s %d", binary.LittleEndian.Uint64(data[i:]), uint32(info), symbols[int(info>>32)-1].Name, int64(binary.LittleEndian.Uint64(data[i+16:]))))
	}
	return out
}

func indexOfSection(f *elf.File, s *elf.Section) int {
	for i, c := range f.Sections {
		if c == s {
			return i
		}
	}
	return -1
}

// frameCorpus is a set of C sources that cover the frame shapes: leaves,
// frames with many callee-saved registers, a frame above one page (probed),
// VLAs, alloca, variadic definitions (capture entries), record results and
// the library of a hosted program (setjmp, unwinding, locale, math).
const frameCorpus = `
#include <alloca.h>
#include <setjmp.h>
#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <math.h>
struct big { long a[9]; };
struct pair { double x, y; };
long ext(long);
double fext(double);
long leaf(long a, long b) { return a * 3 + b; }
long saves(long n) {
    long a = ext(n), b = ext(a), c = ext(b), d = ext(c), e = ext(d), f = ext(e), g = ext(f), h = ext(g), i = ext(h), j = ext(i);
    long s = ext(1);
    return a + b + c + d + e + f + g + h + i + j + s;
}
long bigframe(long n) {
    char buf[20000];
    memset(buf, (int)n, sizeof buf);
    return ext(buf[n]) + buf[100];
}
long vla(long n) {
    int v[n];
    for (long i = 0; i < n; i++) v[i] = (int)ext(i);
    return v[n - 1];
}
long allocas(long n) {
    char *p = alloca(n);
    memset(p, 1, n);
    return ext(p[n - 1]);
}
long sum(int n, ...) {
    va_list ap; va_start(ap, n);
    long s = 0;
    for (int i = 0; i < n; i++) s += va_arg(ap, long);
    va_end(ap);
    return s + ext(n);
}
struct big mk(long n) { struct big b; for (int i = 0; i < 9; i++) b.a[i] = ext(n + i); return b; }
struct pair mp(double v) { struct pair p = { fext(v), fext(v + 1) }; return p; }
long (*fp)(long) = ext;
long recurse(long n) { return n ? recurse(n - 1) + ext(n) : 0; }
double fmath(double x) { return fext(sin(x) + cos(x)); }
long loops(long n) { long s = 0; for (long i = 0; i < n; i++) { s += ext(i); if (s > 100) break; } return s; }
long (*through(void))(long) { return fp; }
long callrec(void) { struct big b = mk(1); struct pair p = mp(2.0); return b.a[2] + (long)p.y + sum(3, 1L, 2L, 3L); }
jmp_buf env;
long sj(long n) { if (setjmp(env)) return 1; return ext(n); }
long double ld(long double a, long double b) { return a * b + ext(1); }
`

// frameCorpus386 is the freestanding corpus of the 386 target.
const frameCorpus386 = `
struct s { int a, b, c; };
extern int ext(int);
struct s mks(int n) { struct s r = { ext(n), ext(n + 1), 3 }; return r; }
int takes(struct s v) { return v.a + ext(v.b); }
int (*fp)(struct s) = takes;
int viafp(int n) { struct s v = { n, 2, 3 }; return fp(v); }
struct s viasret(int n) { struct s r = mks(n); return r; }
int leaf(int a, int b) { return a * 3 + b; }
int many(int n) {
    int a = ext(n), b = ext(a), c = ext(b), d = ext(c), e = ext(d), f = ext(e), g = ext(f), h = ext(g);
    return a + b + c + d + e + f + g + h + ext(1);
}
int bigframe(int n) { char buf[8000]; for (int i = 0; i < 8000; i++) buf[i] = (char)n; return ext(buf[n]); }
unsigned long long shifts(unsigned long long a, int s) { return (a << s) / (unsigned)(s | 1) + ext(2); }
int dv(int a, int b) { return a / b % ext(a); }
`

func emitFrameObject(t testing.TB, source string, arch string, freestanding bool, mutate func(*SourceOptions)) []byte {
	t.Helper()
	opts := SourceOptions{Hosted: !freestanding, IncludeFS: StandardHeaders()}
	if mutate != nil {
		mutate(&opts)
	}
	object, err := EmitObject(TranslationUnit{Source: source, Options: opts}, compile.TargetSpec{Architecture: arch}, abi.C)
	if err != nil {
		t.Fatalf("%s: %v", arch, err)
	}
	return object
}

// collectFrames runs f with the observer set and returns what the object
// writer reported: the tables by function name and the reasons of the rest.
func collectFrames(f func()) (tables map[string]compile.FrameTable, reasons map[string]string) {
	tables = map[string]compile.FrameTable{}
	reasons = map[string]string{}
	ehFrameObserver = func(name, reason string, table *compile.FrameTable) {
		if table != nil {
			tables[name] = *table
		} else {
			reasons[name] = reason
		}
	}
	defer func() { ehFrameObserver = nil }()
	f()
	return
}

func rowsEqual(a, b []compile.FrameRow) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !sameFrameState(a[i], b[i]) || a[i].Offset != b[i].Offset {
			return false
		}
	}
	return true
}

func checkEHFrameAgainstTables(t *testing.T, label string, image []byte, tables map[string]compile.FrameTable, reasons map[string]string) (with, without []string) {
	t.Helper()
	cie, fdes, ok := decodeEHFrame(t, image)
	if !ok {
		t.Fatalf("%s: no .eh_frame", label)
	}
	file, err := elf.NewFile(bytesReader(image))
	if err != nil {
		t.Fatal(err)
	}
	symbols, _ := file.Symbols()
	// A function can have several names (the interposition aliases of the
	// library); they share one FDE, and the table is under the primary name.
	byPlace := map[[2]uint64][]string{}
	var functions []string
	for _, s := range symbols {
		if elf.ST_TYPE(s.Info) == elf.STT_FUNC && s.Section != elf.SHN_UNDEF {
			place := [2]uint64{uint64(s.Section), s.Value}
			byPlace[place] = append(byPlace[place], s.Name)
			functions = append(functions, s.Name)
		}
	}
	seen := map[string]bool{}
	for _, f := range fdes {
		names, ok := byPlace[[2]uint64{uint64(f.section), f.start}]
		if !ok {
			t.Errorf("%s: FDE at section %d offset %d names no function", label, f.section, f.start)
			continue
		}
		var name string
		var table compile.FrameTable
		for _, n := range names {
			if tb, ok := tables[n]; ok {
				name, table = n, tb
			}
		}
		if name == "" {
			t.Errorf("%s: FDE for %v which the writer was given no table for", label, names)
			continue
		}
		for _, n := range names {
			if seen[n] {
				t.Errorf("%s: two FDEs for %s", label, n)
			}
			seen[n] = true
		}
		if f.length != uint64(table.CodeBytes) {
			t.Errorf("%s: %s covers %d bytes, table %d", label, name, f.length, table.CodeBytes)
		}
		if cie.returnColumn != uint64(table.ReturnColumn) {
			t.Errorf("%s: return column %d, table %d", label, cie.returnColumn, table.ReturnColumn)
		}
		if !rowsEqual(f.rows, table.Rows) {
			t.Errorf("%s: %s: decoded rows differ from the table\n got  %+v\n want %+v", label, name, f.rows, table.Rows)
		}
	}
	for name := range tables {
		if !seen[name] {
			t.Errorf("%s: no FDE for %s which has a table", label, name)
		}
	}
	for _, name := range functions {
		if seen[name] || reasons[name] == "" && tables[name].CodeBytes != 0 {
			with = append(with, name)
		} else {
			without = append(without, name)
			if _, ok := reasons[name]; !ok {
				// Library functions share names with their $-prefixed
				// bodies; every function without an FDE has a recorded reason.
				t.Errorf("%s: %s has no FDE and no recorded reason", label, name)
			}
		}
	}
	return
}

func TestEHFrameMatchesFrameTables(t *testing.T) {
	skipOnILP32Host(t)
	for _, arch := range []string{"amd64", "arm64", "386"} {
		t.Run(arch, func(t *testing.T) {
			var image []byte
			tables, reasons := collectFrames(func() {
				if arch == "386" {
					image = emitFrameObject(t, frameCorpus386, arch, true, nil)
					return
				}
				image = emitFrameObject(t, frameCorpus, arch, false, nil)
			})
			with, without := checkEHFrameAgainstTables(t, arch, image, tables, reasons)
			if len(with) < 5 {
				t.Errorf("only %d functions have FDEs", len(with))
			}
			reasonsOf := map[string]int{}
			for _, name := range without {
				reasonsOf[reasons[name]]++
			}
			t.Logf("%s: %d functions with an FDE, %d without: %v", arch, len(with), len(without), reasonsOf)
		})
	}
}

// With -fno-asynchronous-unwind-tables the object is what it was before the
// section existed: no .eh_frame, no section symbols, and the other sections,
// the symbols and the relocations are those of the object that has it.
func TestEHFrameFlagAndOtherSections(t *testing.T) {
	skipOnILP32Host(t)
	for _, arch := range []string{"amd64", "arm64"} {
		on := emitFrameObject(t, frameCorpus, arch, false, nil)
		off := emitFrameObject(t, frameCorpus, arch, false, func(o *SourceOptions) { o.NoUnwindTables = true })
		fon, err := elf.NewFile(bytesReader(on))
		if err != nil {
			t.Fatal(err)
		}
		foff, err := elf.NewFile(bytesReader(off))
		if err != nil {
			t.Fatal(err)
		}
		if foff.Section(".eh_frame") != nil || foff.Section(".rela.eh_frame") != nil {
			t.Errorf("%s: -fno-asynchronous-unwind-tables left .eh_frame", arch)
		}
		if fon.Section(".eh_frame") == nil {
			t.Fatalf("%s: no .eh_frame by default", arch)
		}
		if len(fon.Sections) != len(foff.Sections)+2 {
			t.Errorf("%s: %d sections with and %d without", arch, len(fon.Sections), len(foff.Sections))
		}
		for _, s := range foff.Sections {
			o := fon.Section(s.Name)
			if o == nil {
				t.Errorf("%s: section %s missing from the default object", arch, s.Name)
				continue
			}
			a, _ := s.Data()
			b, _ := o.Data()
			if s.Type == elf.SHT_SYMTAB || s.Type == elf.SHT_STRTAB {
				continue // compared below by content
			}
			if s.Type == elf.SHT_RELA {
				// The symbol numbers move with the section symbols: compare
				// what the relocations name.
				if !slices.Equal(namedRelocations(foff, s), namedRelocations(fon, o)) {
					t.Errorf("%s: relocations of %s differ with and without .eh_frame", arch, s.Name)
				}
				continue
			}
			if !slices.Equal(a, b) {
				t.Errorf("%s: section %s differs with and without .eh_frame", arch, s.Name)
			}
		}
		sym := func(f *elf.File) []string {
			symbols, _ := f.Symbols()
			var out []string
			for _, s := range symbols {
				if elf.ST_TYPE(s.Info) == elf.STT_SECTION {
					continue
				}
				out = append(out, fmt.Sprintf("%s %d %d %d %d", s.Name, s.Info, s.Section, s.Value, s.Size))
			}
			return out
		}
		if !slices.Equal(sym(fon), sym(foff)) {
			t.Errorf("%s: symbols differ with and without .eh_frame", arch)
		}
	}
}

// A function whose bytes carry no table is listed with its reason: the
// groups below are the whole set, per target, in a normal build.
func TestEHFrameCoverageReasons(t *testing.T) {
	skipOnILP32Host(t)
	cases := []struct {
		arch         string
		freestanding bool
		allowed      []string
	}{
		{"amd64", false, []string{"x87 helper", "padding"}},
		{"arm64", false, []string{"padding"}},
	}
	for _, tc := range cases {
		var image []byte
		tables, reasons := collectFrames(func() { image = emitFrameObject(t, frameCorpus, tc.arch, tc.freestanding, nil) })
		with, without := checkEHFrameAgainstTables(t, tc.arch, image, tables, reasons)
		var causes []string
		for _, name := range without {
			cause := reasons[name]
			ok := false
			for _, a := range tc.allowed {
				ok = ok || strings.Contains(cause, a)
			}
			if !ok {
				causes = append(causes, name+": "+cause)
			}
		}
		sort.Strings(causes)
		if len(causes) != 0 {
			t.Errorf("%s: functions without an FDE for an unlisted reason:\n%s", tc.arch, strings.Join(causes, "\n"))
		}
		t.Logf("%s: %d with, %d without (%v)", tc.arch, len(with), len(without), without)
	}
}

// GNU readelf, a decoder of its own, reads the same rows: its table of the
// CFA and of the saved registers at every location equals the frame table.
// readelfView is how readelf shows rows where the return address register has
// no rule of its own at the entry (arm64): DW_CFA_undefined of it is the same
// u as an unsaved register, and the rest of the state carries over.
func readelfView(rows []compile.FrameRow, ra uint16) []compile.FrameRow {
	out := make([]compile.FrameRow, 0, len(rows))
	var last compile.FrameRow
	for _, r := range rows {
		if r.Undefined {
			saved := slices.DeleteFunc(slices.Clone(last.Saved), func(s compile.FrameSave) bool { return s.Register == ra })
			r = compile.FrameRow{Offset: r.Offset, CFARegister: last.CFARegister, CFAOffset: last.CFAOffset, Saved: saved}
		} else {
			last = r
		}
		out = append(out, r)
	}
	return out
}

func TestEHFrameMatchesReadelf(t *testing.T) {
	skipOnILP32Host(t)
	readelf, err := exec.LookPath("readelf")
	if err != nil {
		t.Skip("readelf unavailable")
	}
	cfaRegisters := map[string]uint16{"rsp": 7, "rbp": 6, "esp": 4, "ebp": 5, "sp": 31, "x29": 29}
	savedRegisters := map[string]map[string]uint16{
		"amd64": {"rbx": 3, "rbp": 6, "r12": 12, "r13": 13, "r14": 14, "r15": 15},
		"386":   {"ebx": 3, "ebp": 5, "esi": 6, "edi": 7},
		"arm64": {},
	}
	for x := 19; x <= 29; x++ {
		savedRegisters["arm64"][fmt.Sprintf("x%d", x)] = uint16(x)
	}
	for v := 8; v <= 15; v++ {
		savedRegisters["arm64"][fmt.Sprintf("v%d", v)] = uint16(64 + v)
	}
	for _, arch := range []string{"amd64", "arm64", "386"} {
		t.Run(arch, func(t *testing.T) {
			var image []byte
			tables, _ := collectFrames(func() {
				if arch == "386" {
					image = emitFrameObject(t, frameCorpus386, arch, true, nil)
				} else {
					image = emitFrameObject(t, frameCorpus, arch, false, nil)
				}
			})
			path := filepath.Join(t.TempDir(), "frames.o")
			if err := os.WriteFile(path, image, 0o600); err != nil {
				t.Fatal(err)
			}
			if os.Getenv("EH_KEEP") != "" {
				os.WriteFile(os.Getenv("EH_KEEP")+"."+arch+".o", image, 0o644)
			}
			out, err := exec.Command(readelf, "--debug-dump=frames-interp", path).CombinedOutput()
			if err != nil {
				t.Fatalf("readelf: %v\n%s", err, out)
			}
			file, err := elf.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			symbols, _ := file.Symbols()
			// .text and the section of chain code both start at 0: an FDE at
			// an offset belongs to the function of either.
			names := map[uint64][]string{}
			for _, s := range symbols {
				if elf.ST_TYPE(s.Info) == elf.STT_FUNC && s.Section != elf.SHN_UNDEF {
					names[s.Value] = append(names[s.Value], s.Name)
				}
			}
			file.Close()
			var candidates []compile.FrameTable
			var columns []string
			var fdeStart, fdeEnd uint64
			var entryRow compile.FrameRow
			switch arch {
			case "amd64":
				entryRow = amd64FrameRow(0)
			case "arm64":
				entryRow = arm64FrameRow(0)
			default:
				entryRow = i386FrameRow(4, 4)
			}
			checked, rowsChecked := 0, 0
			var current []compile.FrameRow
			var table compile.FrameTable // the one all candidates share, for the register names
			flush := func() {
				if candidates == nil {
					return
				}
				if len(current) == 0 {
					// readelf prints no row for an FDE that never leaves
					// the CIE's entry state.
					current = []compile.FrameRow{entryRow}
				}
				match := false
				for _, c := range candidates {
					rows := c.Rows
					if arch == "arm64" {
						rows = readelfView(rows, c.ReturnColumn)
					}
					match = match || rowsEqual(current, rows) && uint64(c.CodeBytes) == fdeEnd-fdeStart
				}
				if !match {
					t.Errorf("readelf rows differ from the tables at %#x\n got  %+v\n want %+v", fdeStart, current, candidates[0].Rows)
				}
				checked++
				rowsChecked += len(current)
				candidates = nil
				current = nil
			}
			fde := regexp.MustCompile(`FDE cie=\S+ pc=([0-9a-f]+)\.\.([0-9a-f]+)`)
			for _, line := range strings.Split(string(out), "\n") {
				if m := fde.FindStringSubmatch(line); m != nil {
					flush()
					fdeStart, _ = strconv.ParseUint(m[1], 16, 64)
					fdeEnd, _ = strconv.ParseUint(m[2], 16, 64)
					candidates = nil
					for _, n := range names[fdeStart] {
						if tb, ok := tables[n]; ok {
							candidates = append(candidates, tb)
							table = tb
						}
					}
					if candidates == nil {
						t.Errorf("readelf shows an FDE at %#x with no table", fdeStart)
					}
					columns = nil
					continue
				}
				fields := strings.Fields(line)
				if len(fields) >= 3 && fields[0] == "LOC" {
					columns = fields[2:]
					continue
				}
				if candidates == nil || len(fields) < 3 || columns == nil {
					continue
				}
				loc, err := strconv.ParseUint(fields[0], 16, 64)
				if err != nil || len(fields) != 2+len(columns) {
					continue
				}
				row := compile.FrameRow{Offset: int(loc - fdeStart)}
				// Where the CIE gives the return address a rule (amd64 and
				// 386), DW_CFA_undefined of it shows as u in its column; on
				// arm64 u is also what an unsaved register shows.
				raUndefined := arch != "arm64" && columns[len(columns)-1] == "ra" && fields[len(fields)-1] == "u"
				if raUndefined {
					row.Undefined = true
				} else {
					base, off, ok := strings.Cut(fields[1], "+")
					reg, known := cfaRegisters[base]
					value, err := strconv.Atoi(off)
					if !ok || !known || err != nil {
						t.Fatalf("unrecognized CFA %q", fields[1])
					}
					row.CFARegister, row.CFAOffset = reg, value
					for i, col := range columns {
						cell := fields[2+i]
						if cell == "u" || cell == "s" || cell == "undef" {
							continue
						}
						reg, ok := savedRegisters[arch][col]
						if col == "ra" {
							reg, ok = table.ReturnColumn, true
						}
						if !ok {
							t.Fatalf("unrecognized register column %q", col)
						}
						var off int
						if _, err := fmt.Sscanf(cell, "c%d", &off); err != nil {
							t.Fatalf("unrecognized rule %q", cell)
						}
						row.Saved = append(row.Saved, compile.FrameSave{Register: reg, Offset: off})
					}
					slices.SortFunc(row.Saved, func(a, b compile.FrameSave) int { return int(a.Register) - int(b.Register) })
				}
				current = append(current, row)
			}
			flush()
			if checked < 5 {
				t.Errorf("only %d FDEs compared", checked)
			}
			t.Logf("%s: %d FDEs, %d rows agree with readelf", arch, checked, rowsChecked)
		})
	}
}
