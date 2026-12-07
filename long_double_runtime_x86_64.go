package nyancc

import (
	"fmt"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// longDoubleAMD64Operation returns a SysV function taking (destination, left,
// right). Its x87 operations retain the extended precision of C long double.
func longDoubleAMD64Operation(op longDoubleOperation) ([]byte, error) {
	if op.operator == "cast" {
		return longDoubleAMD64Cast(op.from, op.to)
	}
	var arithmetic byte
	switch op.operator {
	case "+":
		arithmetic = 0xc1 // FADDP ST(1), ST(0)
	case "-":
		arithmetic = 0xe9 // FSUBP ST(1), ST(0)
	case "*":
		arithmetic = 0xc9 // FMULP ST(1), ST(0)
	case "/":
		arithmetic = 0xf9 // FDIVP ST(1), ST(0)
	default:
		return nil, fmt.Errorf("unsupported AMD64 long double operation %q", op.operator)
	}
	return []byte{
		0xdb, 0x2e, // FLDT [RSI]
		0xdb, 0x2a, // FLDT [RDX]
		0xde, arithmetic,
		0xdb, 0x3f, // FSTPT [RDI]
		0xc7, 0x47, 0x0a, 0, 0, 0, 0, // zero the six padding bytes
		0x66, 0xc7, 0x47, 0x0e, 0, 0,
		0xc3,
	}, nil
}

// longDoubleAMD64Cast implements native floating-point conversions. Integer
// conversions are handled separately because unsigned 64-bit values require
// special treatment in the x87 instruction set.
func longDoubleAMD64Cast(from, to frontend.CType) ([]byte, error) {
	var code []byte
	if from.IsLongDouble() && to.IsFloating() && !to.IsLongDouble() {
		code = append(code, 0xdb, 0x2e) // fldt [rsi]
		switch to.Size() {
		case 4:
			code = append(code, 0xd9, 0x1f) // fstps [rdi]
		case 8:
			code = append(code, 0xdd, 0x1f) // fstpl [rdi]
		default:
			return nil, fmt.Errorf("unsupported AMD64 long double cast to %s", to.Name)
		}
		return append(code, 0xc3), nil
	}
	if to.IsLongDouble() && from.IsFloating() && !from.IsLongDouble() {
		switch from.Size() {
		case 4:
			code = append(code, 0xd9, 0x06) // flds [rsi]
		case 8:
			code = append(code, 0xdd, 0x06) // fldl [rsi]
		default:
			return nil, fmt.Errorf("unsupported AMD64 long double cast from %s", from.Name)
		}
		code = append(code, 0xdb, 0x3f, 0xc7, 0x47, 0x0a, 0, 0, 0, 0, 0x66, 0xc7, 0x47, 0x0e, 0, 0, 0xc3)
		return code, nil
	}
	if from.IsInteger() && to.IsLongDouble() {
		switch {
		case from.Size() == 4 && !from.Unsigned:
			code = append(code, 0xdb, 0x06) // fildl [rsi]
		case from.Size() == 4 && from.Unsigned:
			code = append(code, 0x8b, 0x06, 0x50, 0xdf, 0x2c, 0x24, 0x48, 0x83, 0xc4, 0x08)
		case from.Size() == 8 && !from.Unsigned:
			code = append(code, 0xdf, 0x2e) // fildq [rsi]
		case from.Size() == 8 && from.Unsigned:
			// Load floor(n/2) as a signed value, double it exactly, then
			// add n's low bit. The x87 significand holds all 64 bits.
			code = append(code, 0x48, 0x8b, 0x06, 0x48, 0x89, 0xc2,
				0x48, 0xd1, 0xe8, 0x83, 0xe2, 0x01, 0x50, 0x52,
				0xdf, 0x6c, 0x24, 0x08, 0xd8, 0xc0, 0xda, 0x04, 0x24,
				0x48, 0x83, 0xc4, 0x10)
		default:
			return nil, fmt.Errorf("unsupported AMD64 long double cast from %s", from.Name)
		}
		return append(code, 0xdb, 0x3f, 0xc7, 0x47, 0x0a, 0, 0, 0, 0, 0x66, 0xc7, 0x47, 0x0e, 0, 0, 0xc3), nil
	}
	if from.IsLongDouble() && to.IsInteger() {
		if to.Size() == 8 && to.Unsigned {
			// Compare against 2^63. Above that boundary subtract 2^63,
			// convert the remainder, and restore the high bit. Below it,
			// convert directly so small fractional values remain intact.
			return []byte{
				0x48, 0xb8, 0, 0, 0, 0, 0, 0, 0, 0x40, // movabs $2^62, rax
				0x50, 0xdb, 0x2e, // push rax; fldt [rsi]
				0xdf, 0x2c, 0x24, 0xd8, 0xc0, // fildq [rsp]; fadd st(0), st(0)
				0xdf, 0xe9, 0x77, 19, // fucomip st(1); ja low
				0xdf, 0x2c, 0x24, 0xd8, 0xc0, 0xde, 0xe9, // subtract 2^63
				0xdd, 0x0f, 0x48, 0x0f, 0xba, 0x2f, 0x3f, // fisttpq; btsq $63
				0x48, 0x83, 0xc4, 0x08, 0xc3,
				0xdd, 0x0f, 0x48, 0x83, 0xc4, 0x08, 0xc3,
			}, nil
		}
		code = append(code, 0xdb, 0x2e) // fldt [rsi]
		switch {
		case to.Size() == 4 && !to.Unsigned:
			code = append(code, 0xdb, 0x0f) // fisttpl [rdi]
		case to.Size() == 4 && to.Unsigned:
			code = append(code, 0x48, 0x83, 0xec, 0x08, 0xdd, 0x0c, 0x24, 0x8b, 0x04, 0x24, 0x89, 0x07, 0x48, 0x83, 0xc4, 0x08)
		case to.Size() == 8 && !to.Unsigned:
			code = append(code, 0xdd, 0x0f) // fisttpq [rdi]
		default:
			return nil, fmt.Errorf("unsupported AMD64 long double cast to %s", to.Name)
		}
		return append(code, 0xc3), nil
	}
	return nil, fmt.Errorf("unsupported AMD64 long double cast from %s to %s", from.Name, to.Name)
}
