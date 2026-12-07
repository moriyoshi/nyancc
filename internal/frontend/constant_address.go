package frontend

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/big"
)

// maxStaticDataBytes bounds the static and thread-local storage of one program.
// The storage is backed by Go heap memory, so an unbounded size is an
// out-of-memory crash rather than a diagnostic.
const maxStaticDataBytes = 1 << 28

func InitializeCObjects(objects []LinkedIntObject, symbols map[*IntObjectDecl]string, functions map[*IntFunctionDecl]string) (map[string]NativeDataObject, error) {
	data := make(map[string]NativeDataObject, len(objects))
	total := 0
	for _, obj := range objects {
		image, err := InitializeCObject(obj.Declaration, symbols, functions)
		if err != nil {
			return nil, err
		}
		if total > maxStaticDataBytes-image.Size {
			return nil, obj.Declaration.Pos.Errorf("static storage is too large (more than %d bytes in total)", maxStaticDataBytes)
		}
		total += image.Size
		data[obj.Symbol] = image
	}
	return data, nil
}

func InitializeCObject(decl *IntObjectDecl, symbols map[*IntObjectDecl]string, functions map[*IntFunctionDecl]string) (NativeDataObject, error) {
	image := NativeDataObject{Size: decl.Typ.Size(), Align: max(decl.Typ.Align(), decl.Alignment)}
	if image.Size < 0 || image.Size > maxStaticDataBytes {
		return NativeDataObject{}, decl.Pos.Errorf("object %q is too large (%d bytes; the limit is %d)", decl.Name, image.Size, maxStaticDataBytes)
	}
	if decl.Initializer != nil {
		if err := initializeCValue(&image, 0, decl.Typ, decl.Initializer, symbols, functions); err != nil {
			return NativeDataObject{}, decl.Pos.Errorf("initializer for %q: %v", decl.Name, err)
		}
	}
	for _, element := range decl.ArrayInit {
		if err := initializeCElement(&image, element, symbols, functions); err != nil {
			return NativeDataObject{}, decl.Pos.Errorf("initializer for %q at byte %d: %v", decl.Name, element.Offset, err)
		}
	}
	return image, nil
}

func initializeCValue(image *NativeDataObject, offset int, typ CType, expr *IntExpression, symbols map[*IntObjectDecl]string, functions map[*IntFunctionDecl]string) error {
	return initializeCElement(image, CInitElement{Offset: offset, Typ: typ, Expr: expr}, symbols, functions)
}

func initializeCElement(image *NativeDataObject, elem CInitElement, symbols map[*IntObjectDecl]string, functions map[*IntFunctionDecl]string) error {
	offset := elem.Offset
	var value staticAddress
	if elem.Typ.IsComplex() && !elem.Clear {
		v, err := foldComplexConstant(elem.Expr, elem.Typ)
		if err != nil {
			return err
		}
		component := elem.Typ.ComplexComponent()
		end := offset + elem.storageSize()
		if len(image.Contents) < end {
			image.Contents = append(image.Contents, make([]byte, end-len(image.Contents))...)
		}
		for i, part := range []wideArithmeticValue{v.real, v.imag} {
			start := offset + i*component.Size()
			var word [16]byte
			binary.LittleEndian.PutUint64(word[:8], part.bits[0])
			binary.LittleEndian.PutUint64(word[8:], part.bits[1])
			copy(image.Contents[start:start+component.Size()], word[:])
		}
		return nil
	}
	if elem.Typ.IsLongDouble() && !elem.Clear {
		bits, err := FoldLongDoubleConstant(elem.Expr, elem.Typ)
		if err != nil {
			return err
		}
		end := offset + elem.storageSize()
		if len(image.Contents) < end {
			image.Contents = append(image.Contents, make([]byte, end-len(image.Contents))...)
		}
		// 16 bytes on amd64 and arm64; 12 on 386, where the padding is the
		// last two bytes of the storage.
		var word [16]byte
		binary.LittleEndian.PutUint64(word[:8], bits[0])
		binary.LittleEndian.PutUint64(word[8:], bits[1])
		copy(image.Contents[offset:end], word[:])
		return nil
	}
	if elem.Clear && elem.Field == nil {
		end := offset + elem.storageSize()
		if offset < len(image.Contents) {
			clear(image.Contents[offset:min(end, len(image.Contents))])
		}
		remaining := image.Addresses[:0]
		for _, addr := range image.Addresses {
			if addr.Offset < offset || addr.Offset >= end {
				remaining = append(remaining, addr)
			}
		}
		image.Addresses = remaining
		return nil
	}
	if !elem.Clear {
		var err error
		value, err = foldStaticInitializer(elem.Typ, elem.Expr)
		if err != nil {
			return err
		}
		if elem.Field != nil && (value.object != nil || value.function != nil) {
			return fmt.Errorf("address cannot initialize a bit-field")
		}
	}
	if value.function != nil {
		symbol, ok := functions[value.function]
		if !ok {
			return fmt.Errorf("unresolved address of function %q", value.function.Name)
		}
		image.Addresses = append(image.Addresses, NativeDataAddress{Offset: offset, Symbol: symbol, Function: true})
		return nil
	}
	if value.object != nil {
		symbol, ok := symbols[value.object]
		if !ok {
			return fmt.Errorf("unresolved address of %q", value.object.Name)
		}
		image.Addresses = append(image.Addresses, NativeDataAddress{Offset: offset, Symbol: symbol, Addend: value.offset})
		return nil
	}
	bits := value.immediate
	end := offset + elem.storageSize()
	if len(image.Contents) < end {
		image.Contents = append(image.Contents, make([]byte, end-len(image.Contents))...)
	}
	if elem.Field != nil {
		mask := ((uint64(1) << elem.Field.Bits) - 1) << elem.Field.Shift
		bits = bits << elem.Field.Shift & mask
		for i := offset; i < end; i++ {
			image.Contents[i] = (image.Contents[i] &^ byte(mask)) | byte(bits)
			mask >>= 8
			bits >>= 8
		}
		return nil
	}
	var word [8]byte
	binary.LittleEndian.PutUint64(word[:], IntegerStorageBits(bits, elem.Typ))
	copy(image.Contents[offset:end], word[:])
	return nil
}

func foldStaticInitializer(typ CType, expr *IntExpression) (staticAddress, error) {
	if typ.IsPointer() || typ.IsNullptr() {
		return foldPointerConstant(expr)
	}
	if typ.IsBool() && (expr.Typ.IsPointer() || expr.Typ.IsNullptr()) {
		address, err := foldPointerConstant(expr)
		return staticAddress{immediate: constantBoolean(address.object != nil || address.function != nil || address.immediate != 0)}, err
	}
	if !typ.IsArithmetic() {
		return staticAddress{}, fmt.Errorf("expected a scalar static initializer for %s", typ.Name)
	}
	if typ.IsInteger() && !typ.IsBool() && typ.Size() == 8 && expr.Op == "cast" && expr.Typ.Size() == 8 && expr.Left.Typ.IsPointer() {
		// An address converted to a pointer-sized integer is an implementation-
		// defined form of constant expression (6.6p14); the address is relocated.
		return foldPointerConstant(expr.Left)
	}
	if containsComplex(expr) {
		v, err := foldComplexConstant(expr, typ)
		return staticAddress{immediate: v.real.bits[0]}, err
	}
	if containsLongDouble(expr) {
		if err := checkArithmeticConstantForm(expr); err != nil {
			return staticAddress{}, err
		}
		v, err := foldWideArithmetic(expr)
		if err != nil {
			return staticAddress{}, err
		}
		v, err = convertWide(v, typ, expr.fenvRound)
		return staticAddress{immediate: v.bits[0]}, err
	}
	value, err := EvaluateArithmeticConstant(expr)
	if err != nil {
		return staticAddress{}, err
	}
	bits, err := convertArithmeticBits(value, expr.Typ, typ, expr.fenvRound)
	return staticAddress{immediate: bits}, err
}

// The range records the array (or single object) from which pointer
// arithmetic starts. Its upper endpoint permits the one-past address except
// at the end of the placeholder element of an empty flexible array.
type staticAddress struct {
	object         *IntObjectDecl
	function       *IntFunctionDecl
	immediate      uint64
	offset         int64
	low            int64
	high           uint64
	placeholderEnd uint64
}

func foldPointerConstant(expr *IntExpression) (staticAddress, error) {
	if len(expr.Bounds) != 0 {
		return staticAddress{}, fmt.Errorf("static address cannot evaluate variable array bounds")
	}
	if bits, ok, err := constexprScalar(expr); ok || err != nil {
		return staticAddress{immediate: bits}, err
	}
	switch expr.Op {
	case "literal":
		if expr.Literal == 0 {
			return staticAddress{}, nil
		}
	case "cast":
		if expr.Left.Typ.IsPointer() || expr.Left.Typ.IsNullptr() {
			return foldPointerConstant(expr.Left)
		}
		bits, err := EvaluateIntConstant(expr.Left)
		if err != nil {
			return staticAddress{}, err
		}
		return staticAddress{immediate: convertIntBits(bits, expr.Left.Typ, expr.Typ)}, nil
	case "funcaddr":
		switch expr.Left.Op {
		case "function":
			return staticAddress{function: expr.Left.Callee}, nil
		case "deref":
			return foldPointerConstant(expr.Left.Left)
		}
	case "addr", "decay":
		address, err := foldObjectAddress(expr.Left)
		if err != nil {
			return staticAddress{}, err
		}
		if expr.Op == "decay" && address.object == nil && address.function == nil {
			// An array reached through an integer constant converted to a
			// pointer has no tracked bounds (6.6p12).
			return address, nil
		}
		if expr.Op == "decay" {
			size := uint64(expr.Left.Typ.Size())
			start := uint64(address.offset)
			if address.object == nil || address.high-start < size {
				return staticAddress{}, fmt.Errorf("array address is outside its static object")
			}
			address.low = address.offset
			if size != 0 {
				address.high = start + size
			}
		}
		return address, nil
	case "ptradd", "ptrsub":
		address, err := foldPointerConstant(expr.Left)
		if err != nil {
			return staticAddress{}, err
		}
		if address.object == nil && address.function != nil {
			return staticAddress{}, fmt.Errorf("arithmetic on a function pointer")
		}
		bits, err := EvaluateIntConstant(expr.Right)
		if err != nil {
			return staticAddress{}, err
		}
		index := exactIntValue(bits, expr.Right.Typ)
		if address.object == nil {
			// Arithmetic on an integer constant converted to a pointer, as in
			// &((struct S *)0)->array[2] (6.6p12).
			if expr.Left.Typ.Elem.IsVLA() {
				return staticAddress{}, fmt.Errorf("static address offset needs a runtime element size")
			}
			delta := new(big.Int).Mul(index, big.NewInt(int64(expr.Left.Typ.Elem.Size())))
			if expr.Op == "ptrsub" {
				delta.Neg(delta)
			}
			delta.Add(delta, new(big.Int).SetUint64(address.immediate))
			delta.And(delta, new(big.Int).SetUint64(math.MaxUint64))
			address.immediate = delta.Uint64()
			return address, nil
		}
		if expr.Left.Typ.Elem.IsVLA() && index.Sign() != 0 {
			return staticAddress{}, fmt.Errorf("static address offset needs a runtime element size")
		}
		offset := index.Mul(index, big.NewInt(int64(expr.Left.Typ.Elem.Size())))
		if expr.Op == "ptrsub" {
			offset.Neg(offset)
		}
		offset.Add(offset, big.NewInt(address.offset))
		if !offset.IsInt64() || offset.Int64() < address.low || offset.Uint64() > address.high ||
			address.placeholderEnd != 0 && offset.Uint64() == address.placeholderEnd {
			return staticAddress{}, fmt.Errorf("pointer constant is outside its static object")
		}
		address.offset = offset.Int64()
		return address, nil
	case "?:":
		condition, err := EvaluateIntConstant(expr.Left)
		if err != nil {
			return staticAddress{}, err
		}
		if condition != 0 {
			return foldPointerConstant(expr.Right)
		}
		return foldPointerConstant(expr.Otherwise)
	}
	return staticAddress{}, fmt.Errorf("expected a static address or null pointer constant")
}

func foldObjectAddress(expr *IntExpression) (staticAddress, error) {
	if len(expr.Bounds) != 0 {
		return staticAddress{}, fmt.Errorf("static address cannot evaluate variable array bounds")
	}
	switch expr.Op {
	case "string":
		// Type-only prototype checking precedes string materialization.
		return staticAddress{object: &IntObjectDecl{Typ: expr.Typ}, high: uint64(expr.Typ.Size())}, nil
	case "object":
		if expr.Object.ThreadLocal {
			return staticAddress{}, fmt.Errorf("thread-local object %q does not have a static address", expr.Object.Name)
		}
		typ := expr.Object.Typ
		high := uint64(typ.Size())
		if typ.isIncompleteArray() {
			// A separate translation unit or native binding may supply the
			// bound. The address relocates against that object's base.
			high = math.MaxInt64
		}
		return staticAddress{object: expr.Object, high: high}, nil
	case "deref":
		// Address-of and indirection cancel; no memory is accessed.
		return foldPointerConstant(expr.Left)
	case "member":
		base, err := foldObjectAddress(expr.Left)
		if err != nil {
			return staticAddress{}, err
		}
		memberOffset := int64(expr.Member.Offset)
		memberSize := uint64(expr.Member.Typ.Size())
		end := uint64(memberOffset) + memberSize
		if base.object == nil && base.function == nil {
			// Member of a record designated through an integer constant
			// converted to a pointer; only the address is formed (6.6p12).
			base.immediate += uint64(memberOffset)
			return base, nil
		}
		if base.object == nil || base.high-uint64(base.offset) < end || memberOffset > math.MaxInt64-base.offset {
			return staticAddress{}, fmt.Errorf("member address is outside its static object")
		}
		base.offset += memberOffset
		base.low = base.offset
		start := uint64(base.offset)
		if expr.Member.Flexible {
			elem := uint64(expr.Member.Typ.Elem.Size())
			available := base.high - start
			if available < elem {
				// C23 6.7.3.2 models an empty flexible array as one
				// element for address formation, excluding its end.
				base.high = start + elem
				base.placeholderEnd = base.high
			} else {
				// Complete elements can occupy trailing record padding.
				base.high -= available % elem
			}
		} else {
			base.high = start + memberSize
		}
		return base, nil
	default:
		return staticAddress{}, fmt.Errorf("address does not designate static storage")
	}
}
