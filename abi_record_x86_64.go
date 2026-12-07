package nyancc

import (
	"fmt"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// classifyRecordAMD64 applies the System V AMD64 eightbyte classification to
// the scalar, array, and record types supported by this compiler.
func classifyRecordAMD64(t frontend.CType) (abiRecordClass, error) {
	if !t.IsRecord() || t.Record == nil || !t.Record.Complete || t.Size() <= 0 {
		return abiRecordClass{}, fmt.Errorf("cannot classify incomplete or non-record type %s", t.Name)
	}
	if t.Size() > 16 {
		return abiRecordClass{memory: true}, nil
	}
	// Class order here is explicit because X87 and X87UP have special
	// merge rules; a union can combine them with any other class.
	const (
		noClass uint8 = iota
		sse
		integer
		x87
		x87up
		memory
	)
	merge := func(a, b uint8) uint8 {
		if a == b || b == noClass {
			return a
		}
		if a == noClass {
			return b
		}
		if a == memory || b == memory {
			return memory
		}
		if a == integer || b == integer {
			return integer
		}
		if a == x87 || a == x87up || b == x87 || b == x87up {
			return memory
		}
		return sse
	}
	var classes [2]uint8
	var visit func(frontend.CType, int) (bool, error)
	visit = func(v frontend.CType, off int) (bool, error) {
		if v.Align() <= 0 || off%v.Align() != 0 {
			return false, nil
		}
		if v.IsComplex() {
			component := v.ComplexComponent()
			for i := 0; i < 2; i++ {
				ok, err := visit(component, off+i*component.Size())
				if err != nil || !ok {
					return ok, err
				}
			}
			return true, nil
		}
		switch v.Kind {
		case frontend.CRecordObject:
			if v.Record == nil || !v.Record.Complete {
				return false, fmt.Errorf("incomplete record %s", v.Name)
			}
			for _, field := range v.Record.Fields {
				if field.Flexible {
					continue // the fixed portion of the record supplies its ABI size
				}
				if field.BitField {
					if field.Name != "" {
						first := off + field.Offset
						last := first + (field.Shift+field.Bits-1)/8
						for i := first / 8; i <= last/8; i++ {
							classes[i] = merge(classes[i], integer)
						}
					}
					continue
				}
				ok, err := visit(field.Typ, off+field.Offset)
				if err != nil || !ok {
					return ok, err
				}
			}
		case frontend.CArray:
			if v.Elem == nil || v.Count <= 0 {
				return false, fmt.Errorf("incomplete array %s", v.Name)
			}
			for i := 0; i < v.Count; i++ {
				ok, err := visit(*v.Elem, off+i*v.Elem.Size())
				if err != nil || !ok {
					return ok, err
				}
			}
		case frontend.CFloating, frontend.CInteger, frontend.CPointer, frontend.CNullptr:
			if v.Size() <= 0 || off < 0 || off+v.Size() > t.Size() {
				return false, fmt.Errorf("invalid scalar member %s", v.Name)
			}
			if v.IsLongDouble() {
				classes[off/8] = merge(classes[off/8], x87)
				classes[off/8+1] = merge(classes[off/8+1], x87up)
				break
			}
			class := integer
			if v.IsFloating() {
				class = sse
			}
			for i := off / 8; i <= (off+v.Size()-1)/8; i++ {
				classes[i] = merge(classes[i], class)
			}
		default:
			return false, fmt.Errorf("unsupported record member type %s", v.Name)
		}
		return true, nil
	}
	ok, err := visit(t, 0)
	if err != nil {
		return abiRecordClass{}, err
	}
	if !ok {
		return abiRecordClass{memory: true}, nil
	}
	if classes[0] == memory || classes[1] == memory || (classes[1] == x87up && classes[0] != x87) {
		return abiRecordClass{memory: true}, nil
	}
	if classes[0] == x87 && classes[1] == x87up {
		return abiRecordClass{x87: true, pieces: []abiRecordPiece{{offset: 0, size: 16}}}, nil
	}
	var out abiRecordClass
	for i, class := range classes {
		if class != 0 {
			out.pieces = append(out.pieces, abiRecordPiece{offset: i * 8, size: min(8, t.Size()-i*8), floating: class == sse})
		}
	}
	return out, nil
}
