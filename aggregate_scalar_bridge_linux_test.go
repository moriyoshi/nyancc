//go:build linux && (amd64 || arm64)

package nyancc

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/moriyoshi/nyanjit/compile"
)

func TestScalarBridgeRoundTrip(t *testing.T) {
	const source = `
struct payload { float _Complex f; double _Complex d; signed _BitInt(13) s; unsigned _BitInt(37) u; };
struct matrix { signed _BitInt(13) cells[2][2]; };
extern "Go" float _Complex ComplexFloat(float _Complex x, float _Complex y) { return x + x + y; }
extern "Go" double _Complex ComplexDouble(double _Complex x, double _Complex y) { return x + x + x + y; }
extern "Go" signed _BitInt(13) SignedBits(signed _BitInt(13) x) { return x; }
extern "Go" unsigned _BitInt(37) UnsignedBits(unsigned _BitInt(37) x) { return x; }
extern "Go" struct payload Identity(struct payload x) { return x; }
extern "Go" struct payload Transform(struct payload x) {
 x.f += x.f; x.d += 3.0; x.s -= 7; x.u += 9; return x;
}
extern "Go" struct matrix ZArrayBits(struct matrix x) { return x; }
`
	const caller = `package main
import "fixture/native"
func main() {
 var f complex64 = native.ComplexFloat(complex64(complex(1.25, -2)), complex64(complex(-0.5, 3)))
 if f != complex64(complex(2, -1)) { panic("complex64 argument or return") }
 var d complex128 = native.ComplexDouble(complex(1.5, -2.25), complex(-0.5, 0.75))
 if d != complex(4, -6) { panic("complex128 argument or return") }
 var s int16 = native.SignedBits(-2000)
 if s != -2000 || native.SignedBits(8191) != -1 { panic("signed bit integer") }
 var u uint64 = native.UnsignedBits(1<<36 + 7)
 if u != 1<<36 + 7 || native.UnsignedBits(1<<37 + 9) != 9 { panic("unsigned bit integer") }
 p := native.Transform(native.NyanccStruct0{F: complex(1, -2), D: complex(4, 5), S: -20, U: 1<<36})
 if p.F != complex(2, -4) || p.D != complex(7, 5) || p.S != -27 || p.U != 1<<36 + 9 { panic("complex or bit integer struct fields") }
 p = native.Identity(native.NyanccStruct0{S: 8191, U: 1<<37 + 9})
 if p.S != -1 || p.U != 9 { panic("bit integer identity padding") }
 p = native.Transform(native.NyanccStruct0{S: 8191, U: 1<<37 + 9})
 if p.S != -8 || p.U != 18 { panic("bit integer field padding") }
 m := native.ZArrayBits(native.NyanccStruct1{Cells: [2][2]int16{{8191, 8199}, {4096, 4095}}})
 if m.Cells != [2][2]int16{{-1, 7}, {-4096, 4095}} { panic("bit integer array padding") }
}
`
	for _, kind := range []string{"syso", "assembly"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			native := filepath.Join(dir, "native")
			if kind == "syso" {
				if err := EmitSysoPackage(t.Context(), TranslationUnit{Source: source}, compile.TargetSpec{}, SysoOptions{Output: native, Package: "native", Sysroot: sysoTestSysroot(t)}); err != nil {
					t.Fatal(err)
				}
			} else {
				decl, asm, err := EmitGoAssemblyPackage(TranslationUnit{Source: source}, compile.TargetSpec{}, "native", nil)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(native, 0700); err != nil {
					t.Fatal(err)
				}
				for name, content := range map[string]string{"entries.go": decl, "entries_" + runtime.GOARCH + ".s": asm} {
					if err := os.WriteFile(filepath.Join(native, name), []byte(content), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			sums, err := os.ReadFile("go.sum")
			if err != nil {
				t.Fatal(err)
			}
			for name, content := range map[string]string{
				"go.mod": "module fixture\n\ngo 1.26.0\n\nrequire github.com/ebitengine/purego v0.12.0-alpha.2\n",
				"go.sum": string(sums), "main.go": caller,
			} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "run", "-mod=mod", ".")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOARCH="+runtime.GOARCH)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("run scalar bindings: %v\n%s", err, output)
			}
		})
	}
}
