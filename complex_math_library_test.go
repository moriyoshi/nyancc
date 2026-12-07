package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"runtime"
	"testing"
)

func TestComplexMathLibrarySignatures(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		unit, err := translateIntUnitForTarget(TranslationUnit{Source: "#include <complex.h>\n", Options: SourceOptions{IncludeFS: StandardHeaders()}}, arch)
		if err != nil {
			t.Fatal(err)
		}
		var lib complexMathLibrary
		count := 0
		for _, decl := range unit.Declarations {
			if !isComplexMathDeclaration(decl) {
				continue
			}
			count++
			if runtime.GOOS == "linux" {
				ptr, err := lib.resolve(decl)
				if err != nil || ptr == 0 {
					t.Errorf("%s %s: pointer %d: %v", arch, decl.Name, ptr, err)
				}
			}
		}
		if count != 54 {
			t.Errorf("%s: found %d declarations, want 54", arch, count)
		}
		if err := lib.close(); err != nil {
			t.Error(err)
		}
		if err := lib.close(); err != nil {
			t.Error(err)
		}
	}
}

func TestComplexMathLibraryRejectsOtherSignatures(t *testing.T) {
	cx := frontend.ComplexType(frontend.TargetDouble)
	good := frontend.IntFunctionDecl{Name: "csin", Result: cx, Params: []frontend.TargetInt{cx}}
	cases := []frontend.IntFunctionDecl{
		{Name: "csin", Result: frontend.TargetDouble, Params: []frontend.TargetInt{cx}},
		{Name: "csin", Result: cx, Params: []frontend.TargetInt{frontend.TargetDouble}},
		{Name: "csinf", Result: cx, Params: []frontend.TargetInt{cx}},
		{Name: "cpow", Result: cx, Params: []frontend.TargetInt{cx}},
		{Name: "csin", Result: cx, Params: []frontend.TargetInt{cx}, Variadic: true},
		{Name: "csin", Result: cx, Params: []frontend.TargetInt{cx}, Internal: true},
		{Name: "conj", Result: cx, Params: []frontend.TargetInt{cx}},
	}
	if !isComplexMathDeclaration(&good) {
		t.Fatal("rejected matching prototype")
	}
	var lib complexMathLibrary
	for _, decl := range cases {
		addr, err := lib.resolve(&decl)
		if addr != 0 || err != nil {
			t.Errorf("accepted %#v: %d, %v", decl, addr, err)
		}
	}
	if lib.lookup != nil {
		t.Error("loaded library for incompatible declarations")
	}
}
