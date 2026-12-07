package nyancc

import (
	"encoding/binary"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/machine"
)

func TestELFCEntryRelocations(t *testing.T) {
	for _, tc := range []struct {
		arch     string
		encoding machine.RelocationEncoding
		result   abiRecordReturn
	}{
		{"amd64", machine.RelocAMD64Immediate, abiRecordReturn{}},
		{"amd64", machine.RelocAMD64Immediate, abiRecordReturn{x87: true, x87Complex: true}},
		{"arm64", machine.RelocARM64WideMoves, abiRecordReturn{fp: 4}},
	} {
		t.Run(tc.arch, func(t *testing.T) {
			code, relocs, err := encodeELFCEntry(tc.arch, "private.body", tc.result)
			if err != nil {
				t.Fatal(err)
			}
			if len(relocs) != 1 || relocs[0].Symbol != "private.body" || relocs[0].Encoding != tc.encoding {
				t.Fatalf("unexpected relocations: %+v", relocs)
			}
			offset := relocs[0].Offset
			if offset < 4 || offset+16 > len(code) {
				t.Fatalf("invalid relocation offset %d", offset)
			}
			if tc.arch == "amd64" && (code[offset] != 0x49 || code[offset+1] != 0xbb) {
				t.Fatalf("relocation does not point to movabs r11: %x", code[offset:offset+2])
			}
			if tc.arch == "arm64" && binary.LittleEndian.Uint32(code[offset:]) != 0xd2800010 {
				t.Fatalf("relocation does not point to movz x16: %x", code[offset:offset+4])
			}
		})
	}
	if _, _, err := encodeELFCEntry("unknown", "body", abiRecordReturn{}); err == nil {
		t.Fatal("unsupported architecture accepted")
	}
}
