package nyancc

import (
	"fmt"
	"github.com/nyanjit/nyancc/internal/frontend"
	"runtime"
)

// isRealDeclaration recognizes a libm declaration without loading the host
// library, including when emitting code for another supported target.
func (l *complexMathLibrary) isRealDeclaration(decl *frontend.IntFunctionDecl, arch string) (bool, error) {
	if l.realFunctions == nil {
		unit, err := translateIntUnitForTarget(TranslationUnit{
			Source:  "#include <math.h>\n",
			Options: SourceOptions{IncludeFS: StandardHeaders(), Name: "<nyancc/libm>"},
		}, arch)
		if err != nil {
			return false, fmt.Errorf("compile math library declarations: %w", err)
		}
		l.realFunctions = make(map[string]frontend.CType)
		for _, fn := range unit.Declarations {
			if !fn.Internal && fn.Definition == nil {
				l.realFunctions[fn.Name] = frontend.DeclarationFunctionType(fn)
			}
		}
	}
	typ, ok := l.realFunctions[decl.Name]
	if !ok || !frontend.CompatibleExternalCType(typ, frontend.DeclarationFunctionType(decl)) {
		return false, nil
	}
	// GNU libc uses the older integer-returning ABI for these names.
	return !isFromFPFunction(decl.Name), nil
}

func (l *complexMathLibrary) resolveReal(decl *frontend.IntFunctionDecl, arch string) (uintptr, error) {
	if runtime.GOOS != "linux" || !hostedLibcArch(arch) {
		return 0, nil
	}
	ok, err := l.isRealDeclaration(decl, arch)
	if err != nil || !ok {
		return 0, err
	}
	return l.resolveSymbol(decl.Name)
}

func isFromFPFunction(name string) bool {
	switch name {
	case "fromfp", "fromfpf", "fromfpl", "ufromfp", "ufromfpf", "ufromfpl",
		"fromfpx", "fromfpxf", "fromfpxl", "ufromfpx", "ufromfpxf", "ufromfpxl":
		return true
	default:
		return false
	}
}
