//go:build linux && (amd64 || arm64)

package nyancc

import (
	"bytes"
	"debug/elf"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

const freestandingFloatRoundsSource = `
#include <float.h>
int entry(void) { return FLT_ROUNDS; }
`

// Exercise hardware controls directly so the object needs neither libc nor fenv.
const freestandingFloatRoundsCaller = `
extern int entry(void);
int main(void) {
    int result = 0;
#ifdef __x86_64__
    unsigned short saved_x87, x87;
    unsigned int saved_sse, sse;
    __asm__ volatile("fnstcw %0" : "=m"(saved_x87));
    __asm__ volatile("stmxcsr %0" : "=m"(saved_sse));
    const int expected[] = {1, 3, 2, 0};
    for (unsigned int mode = 0; mode < 4; ++mode) {
        x87 = (saved_x87 & ~(3u << 10)) | (mode << 10);
        sse = (saved_sse & ~(3u << 13)) | (mode << 13);
        __asm__ volatile("fldcw %0" : : "m"(x87));
        __asm__ volatile("ldmxcsr %0" : : "m"(sse));
        if (entry() != expected[mode]) result = 1 + mode;
    }
    x87 = saved_x87 & ~(3u << 10);
    sse = (saved_sse & ~(3u << 13)) | (1u << 13);
    __asm__ volatile("fldcw %0" : : "m"(x87));
    __asm__ volatile("ldmxcsr %0" : : "m"(sse));
    if (entry() != -1) result = 5;
    x87 = (saved_x87 & ~(3u << 10)) | (1u << 10);
    sse = saved_sse & ~(3u << 13);
    __asm__ volatile("fldcw %0" : : "m"(x87));
    __asm__ volatile("ldmxcsr %0" : : "m"(sse));
    if (entry() != -1) result = 6;
    __asm__ volatile("fldcw %0" : : "m"(saved_x87));
    __asm__ volatile("ldmxcsr %0" : : "m"(saved_sse));
#else
    unsigned long saved_fpcr, fpcr;
    __asm__ volatile("mrs %0, fpcr" : "=r"(saved_fpcr));
    const int expected[] = {1, 2, 3, 0};
    for (unsigned long mode = 0; mode < 4; ++mode) {
        fpcr = (saved_fpcr & ~(3ul << 22)) | (mode << 22);
        __asm__ volatile("msr fpcr, %0" : : "r"(fpcr));
        if (entry() != expected[mode]) result = 1 + mode;
    }
    __asm__ volatile("msr fpcr, %0" : : "r"(saved_fpcr));
#endif
    return result;
}
`

func TestFreestandingFloatRoundsObject(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			unit := TranslationUnit{Source: freestandingFloatRoundsSource, Options: SourceOptions{IncludeFS: StandardHeaders(), Hosted: false}}
			object, err := EmitObject(unit, compile.TargetSpec{Architecture: arch}, abi.C)
			if err != nil {
				t.Fatal(err)
			}
			f, err := elf.NewFile(bytes.NewReader(object))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			symbols, err := f.Symbols()
			if err != nil {
				t.Fatal(err)
			}
			for _, symbol := range symbols {
				if symbol.Section == elf.SHN_UNDEF && symbol.Name != "" {
					t.Errorf("undefined symbol %q in freestanding object", symbol.Name)
				}
			}
			if arch != runtime.GOARCH {
				return
			}
			dir := t.TempDir()
			path := filepath.Join(dir, "rounds.o")
			if err := os.WriteFile(path, object, 0600); err != nil {
				t.Fatal(err)
			}
			caller := filepath.Join(dir, "main.c")
			if err := os.WriteFile(caller, []byte(freestandingFloatRoundsCaller), 0600); err != nil {
				t.Fatal(err)
			}
			linkObjectFixtures(t, dir, caller, path)
		})
	}
}

func TestFreestandingFloatRoundsGoAssembly(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			unit := TranslationUnit{Source: freestandingFloatRoundsSource, Options: SourceOptions{IncludeFS: StandardHeaders(), Hosted: false}}
			decl, asm, err := EmitGoAssembly(unit, compile.TargetSpec{Architecture: arch}, "main", "Entry")
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			writeSysoCaller(t, dir, "package main\nfunc main() { if got := Entry(); got < 0 || got > 3 { panic(got) } }\n")
			for name, body := range map[string]string{"entry.go": decl, "entry_" + arch + ".s": asm} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			action := "build"
			if arch == runtime.GOARCH {
				action = "run"
			}
			cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), action, ".")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOARCH="+arch)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("Go caller: %v\n%s", err, output)
			}
		})
	}
}

func TestFreestandingFloatRoundsSyso(t *testing.T) {
	dir := t.TempDir()
	unit := TranslationUnit{
		Source:  freestandingFloatRoundsSource + "\nextern \"Go\" int Check(void) { return entry(); }\n",
		Options: SourceOptions{IncludeFS: StandardHeaders(), Hosted: false},
	}
	options := SysoOptions{Output: filepath.Join(dir, "native"), Package: "native", Sysroot: sysoTestSysroot(t)}
	if err := EmitSysoPackage(t.Context(), unit, compile.TargetSpec{}, options); err != nil {
		t.Fatal(err)
	}
	runSysoCaller(t, dir, `package main
import "fixture/native"
func main() { if got := native.Check(); got != 1 { panic(got) } }
`)
}
