package nyancc

import (
	"fmt"
	"github.com/nyanjit/nyancc/internal/frontend"
	"strings"
)

// complexMathLibrary owns a lazily opened libm handle for the C math library.
// Its lifetime must cover all generated calls.
type complexMathLibrary struct {
	lookup        func(string) (uintptr, error)
	release       func() error
	realFunctions map[string]frontend.CType
}

// isComplexMathDeclaration recognizes only the exact signatures provided by
// the C complex math interface. A same-named user function of another type
// must remain an ordinary unresolved symbol.
func isComplexMathDeclaration(decl *frontend.IntFunctionDecl) bool {
	if decl == nil || decl.Internal || decl.Variadic {
		return false
	}
	name := decl.Name
	width := 64
	if strings.HasSuffix(name, "f") {
		name = strings.TrimSuffix(name, "f")
		width = 32
	} else if strings.HasSuffix(name, "l") {
		name = strings.TrimSuffix(name, "l")
		width = 128
	}
	count, realResult := 1, false
	switch name {
	case "cabs", "carg":
		realResult = true
	case "cacos", "casin", "catan", "ccos", "csin", "ctan", "cacosh", "casinh", "catanh", "ccosh", "csinh", "ctanh", "cexp", "clog", "csqrt":
	case "cpow":
		count = 2
	default:
		return false
	}
	if len(decl.Params) != count {
		return false
	}
	first := decl.Params[0].Unqualified()
	if !first.IsComplex() {
		return false
	}
	component := first.ComplexComponent()
	if component.Width != width {
		return false
	}
	for _, param := range decl.Params[1:] {
		if !frontend.CompatibleCType(first, param.Unqualified()) {
			return false
		}
	}
	result := first
	if realResult {
		result = component
	}
	return frontend.CompatibleCType(decl.Result.Unqualified(), result)
}

func (l *complexMathLibrary) resolve(decl *frontend.IntFunctionDecl) (uintptr, error) {
	if !isComplexMathDeclaration(decl) {
		return 0, nil
	}
	return l.resolveSymbol(decl.Name)
}

func (l *complexMathLibrary) resolveSymbol(name string) (uintptr, error) {
	if l.lookup == nil {
		lookup, release, err := openComplexMathLibrary()
		if err != nil {
			return 0, fmt.Errorf("open math library: %w", err)
		}
		l.lookup, l.release = lookup, release
	}
	address, err := l.lookup(name)
	if err != nil {
		return 0, fmt.Errorf("look up GNU math symbol %s: %w", name, err)
	}
	return address, nil
}

func (l *complexMathLibrary) close() error {
	if l.release == nil {
		return nil
	}
	release := l.release
	l.lookup, l.release = nil, nil
	return release()
}
