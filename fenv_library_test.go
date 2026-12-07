package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"runtime"
	"testing"
)

func TestFenvHeaderAndSignatures(t *testing.T) {
	for _, tc := range []struct{ arch, checks string }{
		{"amd64", `static_assert(sizeof(fenv_t)==32 && _Alignof(fenv_t)==4); static_assert(sizeof(fexcept_t)==2 && sizeof(femode_t)==8); static_assert(FE_ALL_EXCEPT==0x3d && FE_DOWNWARD==0x400 && FE_UPWARD==0x800); static_assert(offsetof(fenv_t, __eip)==12 && offsetof(fenv_t, __data_offset)==20 && offsetof(fenv_t, __mxcsr)==28);`},
		{"arm64", `static_assert(sizeof(fenv_t)==8 && _Alignof(fenv_t)==4); static_assert(sizeof(fexcept_t)==4 && sizeof(femode_t)==4); static_assert(FE_ALL_EXCEPT==0x1f && FE_DOWNWARD==0x800000 && FE_UPWARD==0x400000); static_assert(offsetof(fenv_t, __fpsr)==4);`},
	} {
		unit, err := translateIntUnitForTarget(TranslationUnit{Source: "#include <fenv.h>\n#include <stddef.h>\n" + tc.checks + "\n", Options: SourceOptions{IncludeFS: StandardHeaders()}}, tc.arch)
		if err != nil {
			t.Fatalf("%s: %v", tc.arch, err)
		}
		var lib complexMathLibrary
		count := 0
		for _, decl := range unit.Declarations {
			if !isFenvDeclaration(decl, tc.arch) {
				continue
			}
			count++
			if runtime.GOOS == "linux" && runtime.GOARCH == tc.arch {
				p, err := lib.resolveFenv(decl, tc.arch)
				if err != nil || p == 0 {
					t.Errorf("%s: %d, %v", decl.Name, p, err)
				}
			}
		}
		if count != 15 {
			t.Errorf("%s: matched %d declarations, want 15", tc.arch, count)
		}
		if err := lib.close(); err != nil {
			t.Error(err)
		}
	}
}

func TestFenvRejectsMismatchedDeclarations(t *testing.T) {
	cases := []frontend.IntFunctionDecl{
		{Name: "fesetround", Result: frontend.TargetIntType, Params: []frontend.TargetInt{frontend.TargetDouble}},
		{Name: "fesetround", Result: frontend.TargetLong, Params: []frontend.TargetInt{frontend.TargetIntType}},
		{Name: "fegetround", Result: frontend.TargetIntType, Params: []frontend.TargetInt{frontend.TargetIntType}},
		{Name: "fegetround", Result: frontend.TargetIntType, Variadic: true},
		{Name: "fegetround", Result: frontend.TargetIntType, Internal: true},
		{Name: "fegetenv", Result: frontend.TargetIntType, Params: []frontend.TargetInt{frontend.PointerTo(frontend.TargetIntType)}},
		{Name: "fegetexceptflag", Result: frontend.TargetIntType, Params: []frontend.TargetInt{frontend.PointerTo(frontend.TargetUInt), frontend.TargetIntType}},
	}
	var lib complexMathLibrary
	for _, decl := range cases {
		p, err := lib.resolveFenv(&decl, "amd64")
		if p != 0 || err != nil {
			t.Errorf("accepted %#v: %d %v", decl, p, err)
		}
	}
	if lib.lookup != nil {
		t.Fatal("opened libm for mismatched declarations")
	}
}
