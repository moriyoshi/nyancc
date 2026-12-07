package nyancc

import (
	"runtime"
	"testing"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileProgramLinksHostC(t *testing.T) {
	requireJITHost(t)
	libc, err := purego.Dlopen("libc.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Skipf("GNU libc unavailable: %v", err)
	}
	defer purego.Dlclose(libc)
	memset, err := purego.Dlsym(libc, "memset")
	if err != nil {
		t.Fatal(err)
	}
	source := "extern void *memset(void *, int, unsigned long);\n" +
		"extern int host_value;\n" +
		"static void *(*fill)(void *, int, unsigned long) = memset;\n" +
		"static int *value = &host_value;\n" +
		"int write_host(void) { unsigned char buf[2]={}; fill(buf,21,2); " +
		"*value=buf[0]+buf[1]; return fill==memset ? host_value : 0; }\n"

	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			var hostValue int32
			var pin runtime.Pinner
			pin.Pin(&hostValue)
			defer pin.Unpin()
			prog, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, tc.abi, NativeSymbols{
				Functions: map[string]uintptr{"memset": memset},
				Objects:   map[string]uintptr{"host_value": uintptr(unsafe.Pointer(&hostValue))},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer prog.Close()
			assertProgramResult(t, prog, "write_host", 42)
			if hostValue != 42 {
				t.Fatalf("host storage is %d, want 42", hostValue)
			}
			if _, err := prog.Call("memset"); err == nil {
				t.Fatal("native import was exposed as a program entry")
			}
		})
	}
}
