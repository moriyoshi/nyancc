//go:build linux && (amd64 || arm64)

package nyancc

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/compile"
)

func TestEmitGoAssembly(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			decl, asm, err := EmitGoAssembly(TranslationUnit{Source: "long calc(long x, long y) { return x * 10 + y; }\n"}, compile.TargetSpec{Architecture: arch}, "main", "Calc")
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			for name, body := range map[string]string{
				"go.mod":              "module fixture\n\ngo 1.26.0\n",
				"calc.go":             decl,
				"calc_" + arch + ".s": asm,
				"main.go": `package main
import "runtime"
func Calc_nyancc_leaf() {}
func main() {
 done := make(chan struct{})
 go func() { for { select { case <-done: return; default: runtime.GC() } } }()
 defer close(done)
 if got := Mix(-100, 60000, -2000000000, 4000000000, -9, 201); got != -100 + 60000 - 2000000000 + 4000000000 - 9 + 201 { panic(got) }
 if I8(-101) != -101 || U8(250) != 250 || I16(-30000) != -30000 || U16(60000) != 60000 || I32(-2000000000) != -2000000000 || U32(4000000000) != 4000000000 || U64(^uint64(0)) != ^uint64(0) || Zero() != 123 { panic("width") }
 if !Invert(false) || Invert(true) { panic("bool") }
 if Invoke(4) != 34 || Invoke(3) != 27 || Invoke(-4) != 14 { panic("helpers") }
 Calc_nyancc_leaf()
 Nothing()
 Ignore(1, 12345)
 Extra()
 for i := int64(-1000); i < 1000; i++ {
  if got := Calc(i, 12); got != i*10+12 { panic(got) }
  if i%100 == 0 { runtime.Gosched() }
 }
}
`,
			} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			fixtures := []struct{ name, source string }{
				{"Mix", "long f(signed char a, unsigned short b, int c, unsigned int d, long e, unsigned char f) { return (long)a+b+c+d+e+f; }"},
				{"I8", "signed char f(signed char x) { return x; }"},
				{"U8", "unsigned char f(unsigned char x) { return x; }"},
				{"I16", "short f(short x) { return x; }"},
				{"U16", "unsigned short f(unsigned short x) { return x; }"},
				{"I32", "int f(int x) { return x; }"},
				{"U32", "unsigned int f(unsigned int x) { return x; }"},
				{"U64", "unsigned long f(unsigned long x) { return x; }"},
				{"Zero", "int f(void) { return 123; }"},
				{"Nothing", "void f(void) {}"},
				{"Ignore", "void f(char x, short y) {}"},
				{"Invert", "bool f(bool x) { return !x; }"},
				{"Invoke", `
static long calls;
static long leaf(long x) { ++calls; return x * 2; }
static long inner(long x) {
  volatile long values[2] = {x + 1, x + 2};
  if (x < 0) goto negative;
  return leaf(values[1]);
negative:
  return leaf(-values[0]);
}
static void adjust(long *p) { *p += 2; }
long invoke(int n) {
  if (n < 0) { long out = inner(n); return out + calls; }
  long total = 0;
  for (int i = 0; i < n; ++i) total += inner(i);
  adjust(&total);
  return total + calls;
}`},
			}
			for _, fixture := range fixtures {
				d, a, err := EmitGoAssembly(TranslationUnit{Source: fixture.source + "\n"}, compile.TargetSpec{Architecture: arch}, "main", fixture.name)
				if err != nil {
					t.Fatalf("%s: %v", fixture.name, err)
				}
				for name, body := range map[string]string{fixture.name + ".go": d, fixture.name + "_" + arch + ".s": a} {
					if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			extra := "package main\nfunc Extra() {}\n"
			if arch == "arm64" {
				d, a, err := EmitGoAssembly(TranslationUnit{Source: "unsigned long f(char a, short b, int c, long d, unsigned char e, unsigned short f, unsigned int g, unsigned int h) { return ((unsigned long)g << 32) | h; }\n"}, compile.TargetSpec{Architecture: arch}, "main", "Eight")
				if err != nil {
					t.Fatalf("eight arguments: %v", err)
				}
				for name, body := range map[string]string{"eight.go": d, "eight_arm64.s": a} {
					if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
						t.Fatal(err)
					}
				}
				extra = "package main\nfunc Extra() { if Eight(1, 2, 3, 4, 5, 6, 0xfedcba98, 0x76543210) != 0xfedcba9876543210 { panic(\"eight\") } }\n"
			}
			if err := os.WriteFile(filepath.Join(dir, "extra.go"), []byte(extra), 0600); err != nil {
				t.Fatal(err)
			}
			action := "build"
			if arch == runtime.GOARCH {
				action = "run"
			}
			cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), action, ".")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOARCH="+arch)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("run Go caller: %v\n%s\n%s", err, output, asm)
			}
			if arch != runtime.GOARCH {
				if emulator, err := exec.LookPath("qemu-" + map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[arch]); err == nil {
					run := exec.Command(emulator, filepath.Join(dir, "fixture"))
					run.Env = cmd.Env
					if output, err := run.CombinedOutput(); err != nil {
						t.Fatalf("run emulated Go caller: %v\n%s\n%s", err, output, asm)
					}
				}
			}
			vet := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "vet", ".")
			vet.Dir, vet.Env = dir, cmd.Env
			if output, err := vet.CombinedOutput(); err != nil {
				t.Fatalf("vet Go assembly: %v\n%s\n%s", err, output, asm)
			}
		})
	}
}

func TestEmitGoAssemblyRejectsUnsupported(t *testing.T) {
	for _, source := range []string{
		"struct S { long n; int data[]; }; struct S f(struct S x) { return x; }",
		"extern long v; long f(long x, long y) { return x+y+v; }",
		"long g(long); long f(long x, long y) { return g(x)+y; }",
	} {
		if _, _, err := EmitGoAssembly(TranslationUnit{Source: source + "\n"}, compile.TargetSpec{}, "main", "F"); err == nil {
			t.Errorf("accepted %s", strings.TrimSpace(source))
		}
	}
}
