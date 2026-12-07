package nyancc

import (
	"fmt"
	"github.com/nyanjit/nyancc/internal/frontend"
	"strings"
)

type goAssemblyScalar struct {
	size     int
	goType   string
	floating bool
}

func goAssemblyType(t frontend.CType) (goAssemblyScalar, bool) {
	if t.IsPointer() || t.IsNullptr() {
		return goAssemblyScalar{size: 8, goType: "uintptr"}, true
	}
	if t.IsBool() {
		return goAssemblyScalar{size: 1, goType: "bool"}, true
	}
	if t.IsFloating() && !t.IsLongDouble() {
		switch t.Width {
		case 32, 64:
			return goAssemblyScalar{size: t.Width / 8, goType: fmt.Sprintf("float%d", t.Width), floating: true}, true
		}
	}
	if !t.IsInteger() || t.BitPrecise {
		return goAssemblyScalar{}, false
	}
	switch t.Width {
	case 8, 16, 32, 64:
	default:
		return goAssemblyScalar{}, false
	}
	prefix := "int"
	if t.Unsigned {
		prefix = "uint"
	}
	return goAssemblyScalar{size: t.Width / 8, goType: fmt.Sprintf("%s%d", prefix, t.Width)}, true
}

func goAssemblyAlign(offset, alignment int) int { return (offset + alignment - 1) &^ (alignment - 1) }

func goAssemblyScalars(def *frontend.IntFunction) ([]goAssemblyScalar, goAssemblyScalar, error) {
	result, ok := goAssemblyType(def.Result)
	if !ok && !def.Result.IsVoid() {
		return nil, goAssemblyScalar{}, fmt.Errorf("Go assembly requires a pointer, ordinary integer, float, double or void result")
	}
	params := make([]goAssemblyScalar, len(def.Params))
	for i, param := range def.Params {
		params[i], ok = goAssemblyType(param.Typ)
		if !ok {
			return nil, goAssemblyScalar{}, fmt.Errorf("Go assembly parameter %d requires a pointer, ordinary integer, float or double type", i)
		}
	}
	return params, result, nil
}

// goAssemblySignature lays out the pointer-free ABI0 frame and emits transfers
// to the separate integer and floating register banks used by the Go ABI.
func goAssemblySignature(def *frontend.IntFunction, arch, packageName, functionName string) (declaration, loads, store string, argSize int, err error) {
	params, result, err := goAssemblyScalars(def)
	if err != nil {
		return "", "", "", 0, err
	}
	var decl, in, out strings.Builder
	fmt.Fprintf(&decl, "package %s\n\nfunc %s(", packageName, functionName)
	offset, gp, fp := 0, 0, 0
	amdRegs := []string{"AX", "BX", "CX", "DI", "SI", "R8", "R9"}
	for i, p := range params {
		if i != 0 {
			decl.WriteString(", ")
		}
		fmt.Fprintf(&decl, "a%d %s", i, p.goType)
		offset = goAssemblyAlign(offset, p.size)
		var instruction, reg string
		if p.floating {
			if arch == "amd64" {
				instruction = map[int]string{4: "MOVSS", 8: "MOVSD"}[p.size]
				reg = fmt.Sprintf("X%d", fp)
			} else {
				instruction = map[int]string{4: "FMOVS", 8: "FMOVD"}[p.size]
				reg = fmt.Sprintf("F%d", fp)
			}
			fp++
		} else {
			if arch == "amd64" {
				instruction = map[int]string{1: "MOVBQZX", 2: "MOVWQZX", 4: "MOVL", 8: "MOVQ"}[p.size]
				reg = amdRegs[gp]
			} else {
				instruction = map[int]string{1: "MOVBU", 2: "MOVHU", 4: "MOVWU", 8: "MOVD"}[p.size]
				reg = fmt.Sprintf("R%d", gp)
			}
			gp++
		}
		fmt.Fprintf(&in, "\t%s a%d+%d(FP), %s\n", instruction, i, offset, reg)
		offset += p.size
	}
	decl.WriteString(")")
	argSize = offset
	if !def.Result.IsVoid() {
		resultOffset := goAssemblyAlign(offset, 8)
		fmt.Fprintf(&decl, " (ret %s)", result.goType)
		argSize = resultOffset + result.size
		var instruction, reg string
		if result.floating {
			if arch == "amd64" {
				instruction, reg = map[int]string{4: "MOVSS", 8: "MOVSD"}[result.size], "X0"
			} else {
				instruction, reg = map[int]string{4: "FMOVS", 8: "FMOVD"}[result.size], "F0"
			}
		} else if arch == "amd64" {
			instruction, reg = map[int]string{1: "MOVB", 2: "MOVW", 4: "MOVL", 8: "MOVQ"}[result.size], "AX"
		} else {
			instruction, reg = map[int]string{1: "MOVB", 2: "MOVH", 4: "MOVW", 8: "MOVD"}[result.size], "R0"
		}
		fmt.Fprintf(&out, "\t%s %s, ret+%d(FP)\n", instruction, reg, resultOffset)
	}
	decl.WriteString("\n")
	return decl.String(), in.String(), out.String(), argSize, nil
}
