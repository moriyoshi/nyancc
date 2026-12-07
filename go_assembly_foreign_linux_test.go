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

func TestEmitGoAssemblyRecursiveCalls(t *testing.T) {
	const first = `
#include <stdarg.h>
typedef double (*step)(int, double);
extern double peer(int, double);
static double climb(int n, double x) {
    if (!n) return x;
    volatile double saved = x;
    double result = peer(n - 1, x + 0.5);
    return result + (saved == x ? 1.0 : 1000.0);
}
static step selected = climb;
double again(int n, double x) { return selected(n, x); }
extern "Go" double Walk(int n, double x) { return again(n, x); }
extern "Go" int Answer(void) { return 42; }
extern "Go" long Many(long a, long b, long c, long d, long e, long f, long g, long h, long i, double x) {
    return a + b + c + d + e + f + g + h + i + (long)x;
}
struct Pair { long x, y; };
extern "Go" struct Pair Transform(struct Pair p) {
    p.x += p.y;
    return p;
}
extern "Go" double Varied(int n, ...) {
    va_list values;
    va_start(values, n);
    double x = va_arg(values, double);
    int i = va_arg(values, int);
    va_end(values);
    return n + x + i;
}
`
	const separate = `
static long sum(long n) { return n ? n + sum(n - 1) : 0; }
long entry(long n) { return sum(n); }
`
	const second = `
extern double again(int, double);
double peer(int n, double x) {
    if (!n) return x;
    return again(n - 1, x + 0.5);
}
`
	const caller = `package main
import (
    "runtime"
    "sync"
)
func main() {
    var workers sync.WaitGroup
    for i := 0; i < 4; i++ {
        workers.Go(func() {
            for j := 0; j < 24; j++ {
                if Walk(80, 2.5) != 82.5 || Answer() != 42 || Many(1, 2, 3, 4, 5, 6, 7, 8, 9, 2) != 47 { panic("native result") }
                if Transform(NyanccStruct0{X: 25, Y: 17}) != (NyanccStruct0{X: 42, Y: 17}) { panic("aggregate") }
                if Varied(10, float32(12.5), int16(20)) != 42.5 { panic("variadic promotions") }
                if Other(5) != 15 { panic("separately generated entry") }
            }
        })
    }
    runtime.GC()
    workers.Wait()
}
`
	sums, err := os.ReadFile("go.sum")
	if err != nil {
		t.Fatal(err)
	}
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			sources := []TranslationUnit{{Source: first, Options: SourceOptions{IncludeFS: StandardHeaders()}}, {Source: second}}
			spec := compile.TargetSpec{Architecture: arch}
			decl, asm, err := EmitGoAssemblyPackageUnits(sources, spec, "main", nil)
			if err != nil {
				t.Fatal(err)
			}
			otherDecl, otherAsm, err := EmitGoAssembly(TranslationUnit{Source: separate}, spec, "main", "Other")
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			for name, text := range map[string]string{
				"go.mod": "module fixture\n\ngo 1.26.0\n\nrequire github.com/ebitengine/purego v0.12.0-alpha.2\n",
				"go.sum": string(sums), "caller.go": caller, "entries.go": decl, "entries.s": asm,
				"other.go": otherDecl, "other.s": otherAsm,
			} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
					t.Fatal(err)
				}
			}
			tool := filepath.Join(runtime.GOROOT(), "bin", "go")
			env := append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOARCH="+arch)
			for _, action := range []string{"build", "vet"} {
				cmd := exec.Command(tool, action, "-mod=mod", ".")
				cmd.Dir, cmd.Env = dir, env
				if output, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("go %s: %v\n%s", action, err, output)
				}
			}
			binary := filepath.Join(dir, "fixture")
			cmd := exec.Command(binary)
			if arch != runtime.GOARCH {
				emulator, err := exec.LookPath("qemu-" + map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[arch])
				if err != nil {
					t.Logf("cross-built fixture, but emulator unavailable: %v", err)
					return
				}
				loader := map[string]string{"amd64": "/lib64/ld-linux-x86-64.so.2", "arm64": "/lib/ld-linux-aarch64.so.1"}[arch]
				sysroot := os.Getenv("QEMU_LD_PREFIX")
				if _, err := os.Stat(filepath.Join(sysroot, strings.TrimPrefix(loader, "/"))); sysroot == "" || err != nil {
					sysroot = "/"
					if _, err := os.Stat(loader); err != nil {
						t.Logf("cross-built fixture, but target loader unavailable: %v", err)
						return
					}
				}
				cmd = exec.Command(emulator, "-L", sysroot, binary)
			}
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("run fixture: %v\n%s", err, output)
			}
		})
	}
}
