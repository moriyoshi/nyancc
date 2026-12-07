//go:build linux && (amd64 || arm64)

package nyancc

import (
	"bytes"
	"debug/elf"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"unsafe"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

const freestandingAutomaticProbe = `
int entry(void) {
    unsigned char large[65536] = {};
    for (int i = 0; i < 65536; ++i) if (large[i]) return 1;
    large[0] = 19; large[65535] = 23;
    for (int round = 0; round < 128; ++round) {
        int n = 257 + round;
        _Alignas(64) int outer[n] = {};
        if ((unsigned long)outer % 64) return 2;
        for (int i = 0; i < n; ++i) if (outer[i]) return 3;
        outer[0] = round + 1; outer[n-1] = round + 2;
        {
            int m = n + 17;
            int inner[m] = {};
            if ((unsigned long)inner % _Alignof(int)) return 4;
            for (int i = 0; i < m; ++i) if (inner[i]) return 5;
            inner[0] = 7; inner[m-1] = 11;
            if (outer[0] != round + 1 || outer[n-1] != round + 2) return 6;
        }
        if (outer[0] != round + 1 || outer[n-1] != round + 2) return 7;
    }
    return large[0] != 19 || large[65535] != 23 ? 8 : 0;
}
`

// Capture the address while the VLA is alive, then inspect its page after the
// scope exits. The runtime stores its allocation header in the same page.
const freestandingAutomaticLifetimeProbe = `
int live_address(int n, long (*probe)(unsigned long)) {
    volatile unsigned char a[n];
    a[0] = 17;
    a[n - 1] = 25;
    return probe((unsigned long)a & ~4095UL) == 0;
}
unsigned long released_address(int n) {
    unsigned long address;
    {
        volatile unsigned char a[n];
        a[0] = 17;
        a[n - 1] = 25;
        address = (unsigned long)a;
    }
    return address;
}
`

// Invoke mincore directly because this fixture is linked without libc.
const freestandingAutomaticCaller = `
extern int entry(void);
extern unsigned long released_address(int);
extern int live_address(int, long (*)(unsigned long));
static long probe(unsigned long page) {
    unsigned char state;
#ifdef __x86_64__
    long result;
    __asm__ volatile ("syscall" : "=a"(result) : "a"(27L), "D"(page), "S"(1L), "d"(&state) : "rcx", "r11", "memory");
    return result;
#else
    register unsigned long x0 __asm__("x0") = page;
    register long x1 __asm__("x1") = 1;
    register void *x2 __asm__("x2") = &state;
    register long x8 __asm__("x8") = 232;
    __asm__ volatile ("svc 0" : "+r"(x0) : "r"(x1), "r"(x2), "r"(x8) : "memory");
    return (long)x0;
#endif
}
int main(void) {
    unsigned long stack_page = (unsigned long)&stack_page & ~4095UL;
    if (probe(stack_page) != 0) return 90;
    int result = entry();
    if (result) return result;
    if (!live_address(16 * 1024 * 1024, probe)) return 92;
    unsigned long page = released_address(16 * 1024 * 1024) & ~4095UL;
    return probe(page) == -12 ? 0 : 91;
}
`

func TestFreestandingAutomaticObject(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			unit := TranslationUnit{Source: freestandingAutomaticProbe + freestandingAutomaticLifetimeProbe, Options: SourceOptions{IncludeFS: StandardHeaders(), Hosted: false}}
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
			path := filepath.Join(dir, "automatic.o")
			if err := os.WriteFile(path, object, 0600); err != nil {
				t.Fatal(err)
			}
			caller := filepath.Join(dir, "main.c")
			if err := os.WriteFile(caller, []byte(freestandingAutomaticCaller), 0600); err != nil {
				t.Fatal(err)
			}
			linkObjectFixtures(t, dir, caller, path)
		})
	}
}

func TestFreestandingAutomaticGoAssembly(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			unit := TranslationUnit{Source: freestandingAutomaticProbe, Options: SourceOptions{IncludeFS: StandardHeaders(), Hosted: false}}
			decl, asm, err := EmitGoAssembly(unit, compile.TargetSpec{Architecture: arch}, "main", "Entry")
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			writeSysoCaller(t, dir, "package main\nfunc main() { if got := Entry(); got != 0 { panic(got) } }\n")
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

func TestFreestandingAutomaticSyso(t *testing.T) {
	dir := t.TempDir()
	native := filepath.Join(dir, "native")
	unit := TranslationUnit{
		Source:  freestandingAutomaticProbe + "\nextern \"Go\" int Check(void) { return entry(); }\n",
		Options: SourceOptions{IncludeFS: StandardHeaders(), Hosted: false},
	}
	options := SysoOptions{Output: native, Package: "native", Sysroot: sysoTestSysroot(t)}
	if err := EmitSysoPackage(t.Context(), unit, compile.TargetSpec{}, options); err != nil {
		t.Fatal(err)
	}
	runSysoCaller(t, dir, `package main
import "fixture/native"
func main() { if got := native.Check(); got != 0 { panic(got) } }
`)
}

// The JIT must provide implicit allocation and initialization helpers even
// when the translation unit does not request a hosted C library.
func TestFreestandingAutomaticJIT(t *testing.T) {
	requireJITHost(t)
	const copyProbe = `
struct Buffer { unsigned char bytes[8192]; };
int copy_automatic(void) {
    struct Buffer a = {}, b;
    a.bytes[0] = 19;
    a.bytes[8191] = 23;
    b = a;
    a.bytes[1024] = 1;
    a = b;
    return a.bytes[1024] == 0 ? a.bytes[0] + a.bytes[8191] : 0;
}
`
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			unit := TranslationUnit{
				Source:  freestandingAutomaticProbe + freestandingAutomaticLifetimeProbe + copyProbe,
				Options: SourceOptions{IncludeFS: StandardHeaders(), Hosted: false},
			}
			program, err := CompileProgramWithSymbols([]TranslationUnit{unit}, compile.TargetSpec{}, tc.flavor, NativeSymbols{})
			if err != nil {
				t.Fatal(err)
			}
			defer program.Close()
			assertProgramResult(t, program, "entry", 0)
			assertProgramResult(t, program, "copy_automatic", 42)
			address, err := program.Call("released_address", 16*1024*1024)
			if err != nil {
				t.Fatal(err)
			}
			var resident byte
			page := address &^ uintptr(os.Getpagesize()-1)
			_, _, errno := syscall.Syscall(syscall.SYS_MINCORE, page, 1, uintptr(unsafe.Pointer(&resident)))
			if errno != syscall.ENOMEM {
				t.Fatalf("released VLA page remains mapped or mincore failed unexpectedly: %v", errno)
			}
		})
	}
}
