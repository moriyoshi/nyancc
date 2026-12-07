package nyancc

import (
	"encoding/binary"
	"fmt"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/moriyoshi/nyanjit/backend/goregister"
	"github.com/moriyoshi/nyanjit/compile"
)

func fltRoundsTemplate(arch string, context compile.Context, symbol string) (intNativeTemplate, error) {
	var code []byte
	var stackBytes int
	switch arch {
	case "arm64":
		// FPCR encodes nearest, upward, downward and toward zero in that
		// order. Adding one modulo four gives the C FLT_ROUNDS values.
		for _, instruction := range [...]uint32{
			0xd53b4400, // mrs x0, fpcr
			0x53165c00, // ubfx w0, w0, #22, #2
			0x11000400, // add w0, w0, #1
			0x12000400, // and w0, w0, #3
			0xd65f03c0, // ret
		} {
			code = binary.LittleEndian.AppendUint32(code, instruction)
		}
	case "amd64":
		// x87 controls long double, and MXCSR controls float and double.
		// If their rounding modes differ, no single FLT_ROUNDS value applies.
		stackBytes = 8
		code = []byte{
			0x48, 0x83, 0xec, 0x08, // sub rsp, 8
			0xd9, 0x3c, 0x24, // fnstcw [rsp]
			0x0f, 0xae, 0x5c, 0x24, 0x04, // stmxcsr [rsp+4]
			0x0f, 0xb7, 0x04, 0x24, // movzx eax, word [rsp]
			0x8b, 0x4c, 0x24, 0x04, // mov ecx, [rsp+4]
			0x48, 0x83, 0xc4, 0x08, // add rsp, 8
			0xc1, 0xe8, 0x0a, // shr eax, 10
			0x83, 0xe0, 0x03, // and eax, 3
			0xc1, 0xe9, 0x0d, // shr ecx, 13
			0x83, 0xe1, 0x03, // and ecx, 3
			0x39, 0xc8, // cmp eax, ecx
			0x75, 0x0d, // jne .unknown
			// Look up {1, 3, 2, 0} in four two-bit entries.
			0x01, 0xc9, // add ecx, ecx
			0xb8, 0x2d, 0x00, 0x00, 0x00, // mov eax, 0x2d
			0xd3, 0xe8, // shr eax, cl
			0x83, 0xe0, 0x03, // and eax, 3
			0xc3, // ret
			// .unknown
			0xb8, 0xff, 0xff, 0xff, 0xff, // mov eax, -1
			0xc3, // ret
		}
	default:
		return intNativeTemplate{}, fmt.Errorf("FLT_ROUNDS is unavailable on %s", arch)
	}
	frame := leafFrame(arch, len(code))
	if arch == "amd64" {
		frame = fltRoundsAMD64Frame(code)
	}
	options := execution.CodeOptions{
		ABI: abi.C, StackBytes: stackBytes,
		Foreign: context == compile.ContextForeign, External: context == compile.ContextExternal,
	}
	return intNativeTemplate{name: symbol, template: execution.NewTemplate(code, nil, nil, options, goregister.Frame{}), frame: frame}, nil
}
