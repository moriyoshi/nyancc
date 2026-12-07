//go:build linux && amd64

package nyancc

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestEmitObjectARM64CrossTargetEightArguments(t *testing.T) {
	cc, err := exec.LookPath("aarch64-linux-gnu-gcc")
	if err != nil {
		t.Skip("AArch64 cross compiler unavailable")
	}
	qemu, err := exec.LookPath("qemu-aarch64")
	if err != nil {
		t.Skip("AArch64 emulator unavailable")
	}
	const source = `
extern long external7(long, long, long, long, long, long, long);
extern double external8(double, double, double, double, double, double, double, double);
long entry7(long a, long b, long c, long d, long e, long f, long g) {
    return external7(a, b, c, d, e, f, g) + g;
}
double entry8(double a, double b, double c, double d, double e, double f, double g, double h) {
    return external8(a, b, c, d, e, f, g, h) + h;
}
`
	object, err := EmitObject(TranslationUnit{Source: source, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}}, compile.TargetSpec{Architecture: "arm64"}, abi.C)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	objectPath := filepath.Join(dir, "target.o")
	if err := os.WriteFile(objectPath, object, 0600); err != nil {
		t.Fatal(err)
	}
	const caller = `
extern long entry7(long, long, long, long, long, long, long);
extern double entry8(double, double, double, double, double, double, double, double);
long external7(long a, long b, long c, long d, long e, long f, long g) { return a+2*b+3*c+4*d+5*e+6*f+7*g; }
double external8(double a, double b, double c, double d, double e, double f, double g, double h) { return a+b+c+d+e+f+g+h; }
int main(void) { return entry7(1,2,3,4,5,6,7) != 147 || entry8(1,2,3,4,5,6,7,8) != 44; }
__asm__(".global _start\n_start:\n bl main\n mov x8, #93\n svc #0\n");
`
	callerPath := filepath.Join(dir, "main.c")
	if err := os.WriteFile(callerPath, []byte(caller), 0600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "program")
	if out, err := exec.Command(cc, "-nostdlib", "-static", "-fno-stack-protector", "-o", binary, callerPath, objectPath).CombinedOutput(); err != nil {
		t.Fatalf("link: %v\n%s", err, out)
	}
	if out, err := exec.Command(qemu, binary).CombinedOutput(); err != nil {
		t.Fatalf("execute: %v\n%s", err, out)
	}
}
