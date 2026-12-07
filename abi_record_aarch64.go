package nyancc

import (
	"fmt"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// classifyRecordARM64 applies the AAPCS64 homogeneous floating-point
// aggregate rules before the general composite-type size rules.
func classifyRecordARM64(t frontend.CType) (abiRecordClass, error) {
	if !t.IsRecord() || t.Record == nil || !t.Record.Complete || t.Size() <= 0 {
		return abiRecordClass{}, fmt.Errorf("expected a complete record type")
	}
	if pieces, base, ok := arm64Homogeneous(t, 0); ok && len(pieces) > 0 && len(pieces) <= 4 && len(pieces)*base == t.Size() {
		return abiRecordClass{pieces: pieces}, nil
	}
	if t.Size() > 16 {
		return abiRecordClass{memory: true}, nil
	}
	var pieces []abiRecordPiece
	for offset := 0; offset < t.Size(); offset += 8 {
		pieces = append(pieces, abiRecordPiece{offset: offset, size: min(8, t.Size()-offset)})
	}
	return abiRecordClass{pieces: pieces}, nil
}

// For unions the fundamental type must agree across all members, while the
// largest member determines the number and positions of the elements.
func arm64Homogeneous(t frontend.CType, offset int) ([]abiRecordPiece, int, bool) {
	if t.IsComplex() {
		base := t.ComplexComponent().Size()
		return []abiRecordPiece{{offset: offset, size: base, floating: true}, {offset: offset + base, size: base, floating: true}}, base, true
	}
	if t.IsFloating() && (t.Size() == 4 || t.Size() == 8 || t.IsLongDouble()) {
		return []abiRecordPiece{{offset: offset, size: t.Size(), floating: true}}, t.Size(), true
	}
	if t.IsArray() {
		if t.Elem == nil || t.Count <= 0 || t.Count > 4 {
			return nil, 0, false
		}
		var pieces []abiRecordPiece
		base := 0
		for i := 0; i < t.Count; i++ {
			part, size, ok := arm64Homogeneous(*t.Elem, offset+i*t.Elem.Size())
			if !ok || base != 0 && base != size || len(pieces)+len(part) > 4 {
				return nil, 0, false
			}
			base = size
			pieces = append(pieces, part...)
		}
		return pieces, base, len(pieces) != 0
	}
	if !t.IsRecord() || t.Record == nil || !t.Record.Complete {
		return nil, 0, false
	}
	var pieces []abiRecordPiece
	base := 0
	for _, field := range t.Record.Fields {
		if field.BitField && field.Bits == 0 {
			continue
		}
		part, size, ok := arm64Homogeneous(field.Typ, offset+field.Offset)
		if !ok || base != 0 && base != size {
			return nil, 0, false
		}
		base = size
		if t.Record.Union {
			if len(part) > len(pieces) {
				pieces = part
			}
		} else {
			pieces = append(pieces, part...)
		}
		if len(pieces) > 4 {
			return nil, 0, false
		}
	}
	return pieces, base, len(pieces) != 0
}
