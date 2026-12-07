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

func TestAggregateAdapterRoundTrip(t *testing.T) {
	const source = `
struct large { long a; double b; int c; double d; long e; };
struct mixed { int a; double b; };
struct small { long a; long b; };
struct split { long a; float b; float c; };
struct cell { long a; double b; };
struct nested { struct cell first; struct cell samples[2]; int counts[3]; };
static struct large saved;
extern "Go" struct large ALarge(struct large x) {
 x.a += 11; x.b *= 2; x.c -= 3; x.d += 1.5; x.e -= 7; return x;
}
extern "Go" struct mixed BMixed(struct mixed x) { x.a += 5; x.b *= 3; return x; }
extern "Go" long CSpill(long a, long b, long c, long d, long e, long f, long g, long h, struct small x) {
 return a + 2*b + 3*c + 4*d + 5*e + 6*f + 7*g + 8*h + 9*x.a + 10*x.b;
}
extern "Go" struct split DSplit(struct split x) { x.a += 2; x.b += 1; x.c *= 2; return x; }
extern "Go" struct nested ENested(struct nested x) {
 x.first.a += x.counts[2]; x.samples[1].b += x.first.b;
 x.counts[0] += x.samples[0].a;
 return x;
}
extern "Go" long Saved(void) { return saved.a + saved.e; }
extern "Go" void Store(struct large x) { saved = x; }
`
	const caller = `package main
import "fixture/native"
func main() {
 a := native.ALarge(native.NyanccStruct0{A: 13, B: 1.25, C: 12, D: 3.5, E: 30})
 if a.A != 24 || a.B != 2.5 || a.C != 9 || a.D != 5 || a.E != 23 { panic("large aggregate") }
 b := native.BMixed(native.NyanccStruct1{A: 4, B: 2.25})
 if b.A != 9 || b.B != 6.75 { panic("mixed padded aggregate") }
 if v := native.CSpill(1, 2, 3, 4, 5, 6, 7, 8, native.NyanccStruct2{A: 9, B: 10}); v != 385 { panic("spilled aggregate or scalar arguments") }
 d := native.DSplit(native.NyanccStruct3{A: 4, B: 1.5, C: 2.25})
 if d.A != 6 || d.B != 2.5 || d.C != 4.5 { panic("split aggregate") }
 e := native.ENested(native.NyanccStruct5{
   First: native.NyanccStruct4{A: 2, B: 1.5},
   Samples: [2]native.NyanccStruct4{{A: 7, B: 0.5}, {A: 5, B: 4.5}},
   Counts: [3]int32{3, 9, 5},
 })
 if e.First.A != 7 || e.Samples[1].B != 6 || e.Counts != [3]int32{10, 9, 5} { panic("nested aggregate") }
 native.Store(a)
 if native.Saved() != 47 { panic("void aggregate call") }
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
				t.Fatalf("run aggregate bindings: %v\n%s", err, output)
			}
		})
	}
}
