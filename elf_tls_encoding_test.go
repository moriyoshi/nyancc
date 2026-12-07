package nyancc

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"github.com/nyanjit/nyancc/internal/frontend"
	"testing"
)

func TestELFTLSAccessorEncoding(t *testing.T) {
	for _, tc := range []struct {
		arch   string
		relocs []uint32
	}{
		{"amd64", []uint32{uint32(elf.R_X86_64_TLSGD), uint32(elf.R_X86_64_PLT32)}},
		{"arm64", []uint32{uint32(elf.R_AARCH64_TLSDESC_ADR_PAGE21), uint32(elf.R_AARCH64_TLSDESC_LD64_LO12_NC), uint32(elf.R_AARCH64_TLSDESC_ADD_LO12_NC), uint32(elf.R_AARCH64_TLSDESC_CALL)}},
	} {
		t.Run(tc.arch, func(t *testing.T) {
			e, err := newELFObject(tc.arch)
			if err != nil {
				t.Fatal(err)
			}
			e.addData(elfTData, "initialized", false, frontend.NativeDataObject{Size: 8, Align: 8, Contents: []byte{42}})
			e.addData(elfTBSS, "zeroed", false, frontend.NativeDataObject{Size: 64, Align: 32})
			if tc.arch == "amd64" {
				e.addSymbol("__tls_get_addr", elf.STT_FUNC, false, uint16(elf.SHN_UNDEF), 0, 0)
			}
			if err := e.addTLSAccessor("getter", "initialized", 16); err != nil {
				t.Fatal(err)
			}
			data, err := e.file()
			if err != nil {
				t.Fatal(err)
			}
			f, err := elf.NewFile(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{".tdata", ".tbss"} {
				s := f.Section(name)
				if s == nil || s.Flags&elf.SHF_TLS == 0 {
					t.Fatalf("section %s missing TLS flag", name)
				}
			}
			if s := f.Section(".tbss"); s.Type != elf.SHT_NOBITS || s.Size != 64 || s.Addralign != 32 {
				t.Fatalf("bad tbss: %+v", s.SectionHeader)
			}
			syms, err := f.Symbols()
			if err != nil {
				t.Fatal(err)
			}
			found := map[string]bool{}
			for _, s := range syms {
				if s.Name == "initialized" || s.Name == "zeroed" {
					if elf.ST_TYPE(s.Info) != elf.STT_TLS {
						t.Fatalf("%s has type %v", s.Name, elf.ST_TYPE(s.Info))
					}
					found[s.Name] = true
				}
			}
			if len(found) != 2 {
				t.Fatalf("TLS symbols missing: %v", found)
			}
			rel, err := f.Section(".rela.text").Data()
			if err != nil {
				t.Fatal(err)
			}
			if len(rel) != len(tc.relocs)*24 {
				t.Fatalf("unexpected relocation size %d", len(rel))
			}
			for i, typ := range tc.relocs {
				got := uint32(binary.LittleEndian.Uint64(rel[i*24+8:]))
				if got != typ {
					t.Fatalf("relocation %d: got %d want %d", i, got, typ)
				}
			}
		})
	}
}
