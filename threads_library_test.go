package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"runtime"
	"testing"
)

func TestThreadsHeaderAndSignatures(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		unit, err := translateIntUnitForTarget(TranslationUnit{Source: "#include <threads.h>\n", Options: SourceOptions{IncludeFS: StandardHeaders()}}, arch)
		if err != nil {
			t.Fatalf("%s: %v", arch, err)
		}
		var lib threadsLibrary
		var count int
		for _, decl := range unit.Declarations {
			if decl.Pos.Name == "time.h" {
				continue
			}
			count++
			if !isThreadsDeclaration(decl, arch) {
				t.Errorf("%s: header declaration %s not recognized", arch, decl.Name)
				continue
			}
			if runtime.GOOS == "linux" && runtime.GOARCH == arch {
				addr, err := lib.resolve(decl, arch)
				if err != nil || addr == 0 {
					t.Errorf("%s: %x %v", decl.Name, addr, err)
				}
			}
		}
		if count != 25 {
			t.Errorf("%s: got %d threads declarations", arch, count)
		}
		if err := lib.close(); err != nil {
			t.Error(err)
		}
	}
}

func TestThreadsRejectsMismatchedDeclarations(t *testing.T) {
	cases := []frontend.IntFunctionDecl{
		{Name: "thrd_create", Result: frontend.TargetIntType, Params: []frontend.CType{frontend.PointerTo(frontend.TargetULong), frontend.PointerTo(frontend.TargetVoid), frontend.PointerTo(frontend.TargetVoid)}},
		{Name: "thrd_current", Result: frontend.TargetUInt},
		{Name: "thrd_join", Result: frontend.TargetIntType, Params: []frontend.CType{frontend.TargetUInt, frontend.PointerTo(frontend.TargetIntType)}},
		{Name: "thrd_yield", Result: frontend.TargetVoid, Variadic: true},
		{Name: "thrd_yield", Result: frontend.TargetVoid, Internal: true},
		{Name: "mtx_lock", Result: frontend.TargetIntType, Params: []frontend.CType{frontend.PointerTo(frontend.TargetIntType)}},
	}
	var lib threadsLibrary
	for _, decl := range cases {
		addr, err := lib.resolve(&decl, "amd64")
		if addr != 0 || err != nil {
			t.Errorf("accepted %s: %x %v", decl.Name, addr, err)
		}
	}
	if lib.lookup != nil {
		t.Fatal("opened libc for mismatched declarations")
	}
}
