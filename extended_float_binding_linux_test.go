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

func TestExtendedFloatBindingRoundTrip(t *testing.T) {
	const source = `

struct payload { char a; long double value; char b; };
extern "Go" struct payload Struct(struct payload x) { return x; }
extern "Go" long double Wide(void) { return 0x1.0000000000000002p0L; }
extern "Go" long double Scalar(char a, long double x, char b, long double y) {
 return a == 17 && b == 29 ? x : y;
}
extern "Go" long double _Complex Pair(void) {
 return __nyancc_cmplxl(0x1.0000000000000002p0L, -0x1.0000000000000002p0L);
}
extern "Go" long double _Complex Complex(char a, long double _Complex x, char b, long double _Complex y) {
 return a == 17 && b == 29 ? x : y;
}
extern "Go" long double _Complex Mixed(char a, long double x, char b, long double _Complex y) {
 return a == 17 && b == 29 ? __nyancc_cmplxl(x, x) : y;
}
`
	const caller = `package main
import (
 "fixture/native"
 "runtime"
 "unsafe"
)
func equal(a, b [16]byte) bool {
 n := 16
 if runtime.GOARCH == "amd64" { n = 10 }
 return string(a[:n]) == string(b[:n])
}
func padded(a [16]byte) [16]byte {
 if runtime.GOARCH == "amd64" { for i := 10; i < 16; i++ { a[i] = byte(i + 100) } }
 return a
}
func clean(a [16]byte) bool {
 if runtime.GOARCH == "amd64" { for _, b := range a[10:] { if b != 0 { return false } } }
 return true
}
func part(a [32]byte, i int) (b [16]byte) { copy(b[:], a[i*16:(i+1)*16]); return }
func main() {
 var expected [16]byte
 if runtime.GOARCH == "amd64" {
  expected[0], expected[7], expected[8], expected[9] = 1, 0x80, 0xff, 0x3f
 } else {
  expected[6], expected[14], expected[15] = 2, 0xff, 0x3f
 }
 x := native.Wide()
 if !equal(x, expected) { panic("wide literal lost precision") }
 var zero [16]byte
 dirty := padded(x)
 out := native.Scalar(17, dirty, 29, zero)
 if !equal(out, expected) || !clean(out) { panic("scalar output padding") }
 if !equal(native.Scalar(17, x, 29, zero), expected) || !equal(native.Scalar(0, zero, 0, x), expected) { panic("scalar argument alignment or return") }
 p := native.Pair()
 neg := expected
 if runtime.GOARCH == "amd64" { neg[9] |= 0x80 } else { neg[15] |= 0x80 }
 if !equal(part(p, 0), expected) || !equal(part(p, 1), neg) { panic("complex literal or return") }
 var empty [32]byte
 dirtyPair := p
 if runtime.GOARCH == "amd64" { for i := 10; i < 16; i++ { dirtyPair[i], dirtyPair[i+16] = byte(i+100), byte(i+110) } }
 cleanPair := native.Complex(17, dirtyPair, 29, empty)
 if !equal(part(cleanPair, 0), expected) || !equal(part(cleanPair, 1), neg) || !clean(part(cleanPair, 0)) || !clean(part(cleanPair, 1)) { panic("complex output padding") }
 for _, v := range [][32]byte{native.Complex(17, p, 29, empty), native.Complex(0, empty, 0, p)} {
  if !equal(part(v, 0), expected) || !equal(part(v, 1), neg) { panic("complex argument alignment or return") }
 }
 record := native.NyanccStruct0{A: 17, Value: dirty, B: 29}
 if unsafe.Sizeof(record) != 48 || unsafe.Offsetof(record.Value) != 16 || unsafe.Offsetof(record.B) != 32 { panic("struct layout") }
 returned := native.Struct(record)
 if returned.A != 17 || returned.B != 29 || !equal(returned.Value, expected) { panic("struct round trip") }
 m := native.Mixed(17, x, 29, empty)
 if !equal(part(m, 0), expected) || !equal(part(m, 1), expected) { panic("mixed scalar and complex arguments") }
 m = native.Mixed(0, zero, 0, p)
 if !equal(part(m, 0), expected) || !equal(part(m, 1), neg) { panic("mixed complex fallback") }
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
			for name, content := range map[string]string{"go.mod": "module fixture\n\ngo 1.26.0\n\nrequire github.com/ebitengine/purego v0.12.0-alpha.2\n", "go.sum": string(sums), "main.go": caller} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "run", "-mod=mod", ".")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOARCH="+runtime.GOARCH)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("run extended float bindings: %v\n%s", err, output)
			}
		})
	}
}
