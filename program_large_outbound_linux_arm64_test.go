//go:build linux && arm64

package nyancc

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

// Exercise offsets past 4095 bytes with a native AAPCS64 callee. The 520
// integer arguments alone produce 512 stack words after x0-x7 are filled.
func TestARM64LargeOutboundNative(t *testing.T) {
	requireJITHost(t)
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("C compiler unavailable")
	}
	var params, args strings.Builder
	for i := 0; i < 520; i++ {
		if i != 0 {
			params.WriteString(", ")
			args.WriteString(", ")
		}
		fmt.Fprintf(&params, "long a%d", i)
		fmt.Fprintf(&args, "%dL", i+1)
	}
	for i := 0; i < 10; i++ {
		fmt.Fprintf(&params, ", double d%d", i)
		fmt.Fprintf(&args, ", %d.5", i+1)
	}
	common := "struct Big { long a, b, c; }; struct H { double a, b; };\n"
	condition := "a0 == 1 && a7 == 8 && a8 == 9 && a510 == 511 && a519 == 520 && d0 == 1.5 && d7 == 8.5 && d8 == 9.5 && d9 == 10.5"
	native := common + "#include <stdarg.h>\n" +
		"struct Big fixed(" + params.String() + ") { struct Big r = { " + condition + ", a518, a519 }; return r; }\n" +
		"struct H homogeneous(" + params.String() + ") { struct H r = { " + condition + ", d9 }; return r; }\n" +
		`int varied(int marker, ...) {
			va_list ap; va_start(ap, marker);
			int ok = marker == 77;
			for (int i = 0; i < 520; i++) if (va_arg(ap, long) != i + 1) ok = 0;
			for (int i = 0; i < 10; i++) if (va_arg(ap, double) != i + 1.5) ok = 0;
			va_end(ap); return ok;
		}`
	dir := t.TempDir()
	src, so := filepath.Join(dir, "fixture.c"), filepath.Join(dir, "fixture.so")
	if err := os.WriteFile(src, []byte(native), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(cc, "-std=c11", "-O0", "-shared", "-fPIC", "-o", so, src).CombinedOutput(); err != nil {
		t.Fatalf("compile native fixture: %v\n%s", err, out)
	}
	lib, err := purego.Dlopen(so, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Fatal(err)
	}
	defer purego.Dlclose(lib)
	symbols := NativeSymbols{Functions: map[string]uintptr{}}
	for _, name := range []string{"fixed", "homogeneous", "varied"} {
		symbols.Functions[name], err = purego.Dlsym(lib, name)
		if err != nil {
			t.Fatal(err)
		}
	}
	source := common + "extern struct Big fixed(" + params.String() + ");\n" +
		"extern struct H homogeneous(" + params.String() + ");\n" +
		"extern int varied(int, ...);\n" +
		"int entry(void) { struct Big b = fixed(" + args.String() + "); " +
		"struct H h = homogeneous(" + args.String() + "); " +
		"return b.a == 1 && b.b == 519 && b.c == 520 && h.a == 1 && h.b == 10.5 && varied(77, " + args.String() + "); }\n"
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		t.Run(map[abi.Flavor]string{abi.C: "C", abi.Go: "Go"}[flavor], func(t *testing.T) {
			program, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, flavor, symbols)
			if err != nil {
				t.Fatal(err)
			}
			defer program.Close()
			assertProgramResult(t, program, "entry", 1)
		})
	}
}
