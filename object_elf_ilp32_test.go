package nyancc

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"io"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/machine"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// The 386 writer turns NyanJIT's symbol and code-base loads into R_386_32
// relocations in a REL section: the addend lives in the relocated field.
func TestELF386Relocations(t *testing.T) {
	e, err := newELFObject("386")
	if err != nil {
		t.Fatal(err)
	}
	// 0: mov eax, sym      (Reloc386Immediate at 0)
	// 5: mov ecx, 0x1111; mov edx, 0x2222  (Reloc386WideImmediate at 5, high word zero)
	// 15: mov ebx, &literal (a symbol-less Reloc386Literal: the field holds 0x40)
	// 20: movsd xmm0, [0x24] (an SSE literal load, field at +4)
	code := []byte{
		0xb8, 0x11, 0x11, 0x11, 0x11,
		0xb9, 0xff, 0xff, 0xff, 0xff, 0xba, 0xff, 0xff, 0xff, 0xff,
		0xbb, 0x40, 0, 0, 0,
		0xf2, 0x0f, 0x10, 0x05, 0x24, 0, 0, 0,
		0xc3,
	}
	relocs := []machine.Relocation{
		{Symbol: "target", Offset: 0, Encoding: machine.Reloc386Immediate},
		{Symbol: "wide", Offset: 5, Encoding: machine.Reloc386WideImmediate},
		{Offset: 15, TargetOffset: 0x40, Encoding: machine.Reloc386Literal},
		{Offset: 20, TargetOffset: 0x24, Encoding: machine.Reloc386Literal},
	}
	e.addSymbol("target", elf.STT_FUNC, false, elfNull, 0, 0)
	e.addSymbol("wide", elf.STT_OBJECT, false, elfNull, 0, 0)
	if err := e.addText("fn", false, append([]byte(nil), code...), 16, relocs, objectFrame{}); err != nil {
		t.Fatal(err)
	}
	// A second function proves the offsets are relative to the section.
	if err := e.addText("fn2", false, append([]byte(nil), code...), 16, relocs, objectFrame{}); err != nil {
		t.Fatal(err)
	}
	image, err := e.file()
	if err != nil {
		t.Fatal(err)
	}
	file, err := elf.NewFile(bytesReader(image))
	if err != nil {
		t.Fatal(err)
	}
	if file.Class != elf.ELFCLASS32 || file.Machine != elf.EM_386 {
		t.Fatalf("class %v machine %v", file.Class, file.Machine)
	}
	text := file.Section(".text")
	rel := file.Section(".rel.text")
	if text == nil || rel == nil || rel.Type != elf.SHT_REL || rel.Link == 0 {
		t.Fatalf("sections: text %v, rel %v", text, rel)
	}
	body, _ := text.Data()
	data, _ := rel.Data()
	symbols, err := file.Symbols()
	if err != nil {
		t.Fatal(err)
	}
	type entry struct {
		offset uint32
		symbol string
		addend uint32
	}
	var got []entry
	for i := 0; i+8 <= len(data); i += 8 {
		off := binary.LittleEndian.Uint32(data[i:])
		info := binary.LittleEndian.Uint32(data[i+4:])
		if elf.R_386(info&0xff) != elf.R_386_32 {
			t.Errorf("relocation %d has type %v", i/8, elf.R_386(info&0xff))
		}
		got = append(got, entry{off, symbols[info>>8-1].Name, binary.LittleEndian.Uint32(body[off:])})
	}
	var want []entry
	for _, base := range []uint32{0, 32} {
		want = append(want,
			entry{base + 1, "target", 0},
			entry{base + 6, "wide", 0},
			entry{base + 16, "fn", 0x40},
			entry{base + 24, "fn", 0x24},
		)
		if base == 32 {
			want[len(want)-2].symbol, want[len(want)-1].symbol = "fn2", "fn2"
		}
	}
	if len(got) != len(want) {
		t.Fatalf("%d relocations, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("relocation %d is %+v, want %+v", i, got[i], want[i])
		}
	}
	// The high word of the wide load is zero: a 32-bit address space.
	if v := binary.LittleEndian.Uint32(body[11:]); v != 0 {
		t.Errorf("high word %#x", v)
	}
}

// A pointer in data carries its addend in the data, as REL requires.
func TestELF386DataAddend(t *testing.T) {
	e, err := newELFObject("386")
	if err != nil {
		t.Fatal(err)
	}
	e.addSymbol("elsewhere", elf.STT_OBJECT, false, elfNull, 0, 0)
	offset := e.addData(elfData, "p", false, frontendNativeData(8, 4))
	e.addPointer(elfRelaData, offset+4, "elsewhere", 12)
	image, err := e.file()
	if err != nil {
		t.Fatal(err)
	}
	file, err := elf.NewFile(bytesReader(image))
	if err != nil {
		t.Fatal(err)
	}
	data, _ := file.Section(".data").Data()
	if got := binary.LittleEndian.Uint32(data[4:]); got != 12 {
		t.Errorf("implicit addend %d, want 12", got)
	}
	if got := binary.LittleEndian.Uint32(data[:4]); got != 0 {
		t.Errorf("neighbouring word %d, want 0", got)
	}
}

func bytesReader(b []byte) io.ReaderAt { return bytes.NewReader(b) }

func frontendNativeData(size, align int) frontend.NativeDataObject {
	return frontend.NativeDataObject{Size: size, Align: align, Contents: make([]byte, size)}
}
