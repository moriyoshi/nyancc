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

// A .syso package for linux/386, written by this (64-bit) process through Bao
// and run as a 386 program under qemu-i386 with the i386 glibc sysroot of
// scripts/i386-sysroot.sh (NYANCC_I386_SYSROOT overrides the default
// ~/.cache/nyancc-i386/sysroot/usr/i686-linux-gnu).
func TestEmitSysoPackage386(t *testing.T) {
	sysroot := os.Getenv("NYANCC_I386_SYSROOT")
	if sysroot == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Skip(err)
		}
		sysroot = filepath.Join(home, ".cache", "nyancc-i386", "sysroot", "usr", "i686-linux-gnu")
	}
	if _, err := os.Stat(filepath.Join(sysroot, "lib")); err != nil {
		t.Skipf("i386 sysroot unavailable (scripts/i386-sysroot.sh): %v", err)
	}
	qemu, err := exec.LookPath("qemu-i386")
	if err != nil {
		t.Skipf("qemu-i386 unavailable: %v", err)
	}
	dir := t.TempDir()
	const source = `
static int counter;
extern "Go" int Next(int step) { counter += step; return counter; }
extern "Go" double Scale(double v, int k) { return v * k; }
extern "Go" long long Wide(long long a, long long b) { return a * b; }
extern "Go" int Length(const char *s) { int n = 0; while (s[n]) n++; return n; }
`
	native := filepath.Join(dir, "native")
	if err := EmitSysoPackage(t.Context(), TranslationUnit{Source: source}, compile.TargetSpec{Architecture: "386"}, SysoOptions{Output: native, Package: "native", Sysroot: sysroot}); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(native, "*_linux_386.syso"))
	if len(files) == 0 {
		t.Fatal("no linux/386 .syso file written")
	}
	writeSysoCaller(t, dir, `package main
import ("fmt"; "unsafe"; "fixture/native")
func main() {
	b := append([]byte("forty-two"), 0)
	if native.Next(20) != 20 || native.Next(22) != 42 || native.Scale(1.5, 4) != 6 || native.Wide(1<<20, 1<<20) != 1<<40 || native.Length(uintptr(unsafe.Pointer(&b[0]))) != 9 {
		panic("386 syso")
	}
	fmt.Println("ok")
}
`)
	binary := filepath.Join(dir, "caller")
	build := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-mod=mod", "-o", binary, ".")
	build.Dir = dir
	build.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off", "CGO_ENABLED=0", "GOARCH=386")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build the 386 caller: %v\n%s", err, output)
	}
	run := exec.Command(qemu, binary)
	run.Env = append(os.Environ(), "QEMU_LD_PREFIX="+sysroot)
	output, err := run.CombinedOutput()
	if err != nil || strings.TrimSpace(string(output)) != "ok" {
		t.Fatalf("run the 386 caller: %v\n%s", err, output)
	}
	// Records and variadic definitions need the packed entries that 386 does not have.
	err = EmitSysoPackage(t.Context(), TranslationUnit{Source: `extern "Go" int Sum(int n, ...) { return n; }` + "\n"}, compile.TargetSpec{Architecture: "386"}, SysoOptions{Output: filepath.Join(dir, "variadic"), Package: "variadic", Sysroot: sysroot})
	if err == nil || !strings.Contains(err.Error(), "not yet supported on 386") {
		t.Fatalf("variadic 386 syso entry: error %v", err)
	}
}
