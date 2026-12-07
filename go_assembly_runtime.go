package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"strings"
)

const (
	goAssemblyLibcName   = "libc.so.6"
	goAssemblyLibmName   = "libm.so.6"
	goAssemblyLibgccName = "libgcc_s.so.1"
)

// goAssemblyRuntimeImport recognizes private symbols introduced by lowering.
// Ordinary external declarations are resolved separately.
func goAssemblyRuntimeImport(symbol string) (library, native string) {
	switch symbol {
	case vlaAllocSymbol, vlaFreeSymbol, vlaZeroSymbol, vlaAbortSymbol:
		return goAssemblyLibcName, objectRuntimeSymbol(symbol)
	case frontend.FenvGetRoundSymbol, frontend.FenvSetRoundSymbol:
		return goAssemblyLibmName, objectRuntimeSymbol(symbol)
	}
	if name, ok := strings.CutPrefix(symbol, atomicRuntimeSymbol("")); ok && name != "" {
		return atomicLibraryName, name
	}
	if name, ok := strings.CutPrefix(symbol, libgccBuiltinSymbol("")); ok && name != "" {
		return goAssemblyLibgccName, name
	}
	return "", ""
}
