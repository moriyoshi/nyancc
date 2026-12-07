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

	"github.com/moriyoshi/bao/linuxelf"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

const freestandingLibraryProbe = `
#include <string.h>
#include <stdbit.h>
#include <stdlib.h>
#include <stdalign.h>

int entry(void) {
  char a[32], b[32];
  const char *repeated = "abaca";
  unsigned char high[] = { 0x80, 0xff, 0 };
  unsigned char low[] = { 0x7f, 0xff, 0 };
  void *(*copy)(void *, const void *, size_t) = memcpy;
  void *(*find)(const void *, int, size_t) = (memchr);
  unsigned int (*count)(unsigned char) = stdc_count_ones_uc;
  if (memset(a, 0x161, sizeof a) != a || a[0] != 'a' || a[31] != 'a') return 1;
  if (copy(a, "abcdef", 7) != a || memcmp(a, "abcdef", 7)) return 2;
  if (memmove(a+2, a, 5) != a+2 || memcmp(a, "ababcde", 7)) return 3;
  if (memmove(a, a+2, 5) != a || memcmp(a, "abcde", 5)) return 4;
  if (memccpy(b, "abcde", 'c', 5) != b+3 || memcmp(b, "abc", 3)) return 5;
  if (memccpy(b, "abc", 'z', 3) != 0 || memccpy(b, "abc", 'a', 0) != 0) return 6;
  if (memcmp(high, low, 1) <= 0 || memcmp(low, high, 1) >= 0 || memcmp(high, low, 0)) return 7;
  if (find(high, 0x1ff, 2) != high+1 || find(high, 0xff, 1) != 0) return 8;
  if (memset_explicit(b, 0x142, 2) != b || b[0] != 'B' || b[1] != 'B') return 9;
  if (strcpy(a, "ab") != a || strcat(a, "cd") != a || strncat(a, "efgh", 2) != a || strcmp(a, "abcdef")) return 10;
  memset(b, 'x', sizeof b);
  if (strncpy(b, "ab", 5) != b || b[0] != 'a' || b[1] != 'b' || b[2] || b[3] || b[4] || b[5] != 'x') return 11;
  if (strncpy(b, "abcdef", 3) != b || b[3] != 0 || strncmp(b, "abcxyz", 3)) return 12;
  if (strcmp((char *)high, (char *)low) <= 0 || strncmp((char *)low, (char *)high, 1) >= 0 || strncmp("a", "b", 0)) return 13;
  if (strlen(a) != 6 || strlen("") != 0) return 14;
  if ((strchr)(a, 'c') != a+2 || (strchr)(a, 0) != a+6 || (strchr)(a, 'z') != 0) return 15;
  if ((strrchr)(repeated, 'a') != repeated+4 || (strrchr)(a, 0) != a+6 || (strrchr)(a, 'z') != 0) return 16;
  if (strspn("aabcx", "abc") != 4 || strspn("abc", "") != 0 || strcspn("abcde", "dx") != 3 || strcspn("abc", "") != 3) return 17;
  if ((strpbrk)(a, "xe") != a+4 || (strpbrk)(a, "xz") != 0 || (strstr)(a, "cd") != a+2 || (strstr)(a, "") != a || (strstr)(a, "dg") != 0) return 18;
  if (stdc_leading_zeros((unsigned char)1) != 7 || stdc_leading_ones((unsigned char)0xf0) != 4 || stdc_trailing_zeros(8U) != 3 || stdc_trailing_ones(7U) != 3) return 19;
  if (stdc_first_leading_zero((unsigned char)0xf0) != 5 || stdc_first_leading_one((unsigned char)1) != 8 || stdc_first_trailing_zero(7U) != 4 || stdc_first_trailing_one(8U) != 4) return 20;
  if (stdc_count_zeros((unsigned char)1) != 7 || count(7) != 3 || !stdc_has_single_bit(8UL) || stdc_has_single_bit(0U)) return 21;
  if (stdc_bit_width(9ULL) != 4 || stdc_bit_floor(9U) != 8 || stdc_bit_ceil(9U) != 16 || stdc_bit_ceil(0U) != 1) return 22;
  alignas(64) unsigned char aligned[64];
  if (memalignment(0) != 0 || memalignment(aligned) < 64 || memalignment(aligned+1) != 1 || memalignment(aligned+2) != 2 || memalignment(aligned+4) != 4) return 23;
  return 0;
}
`

func TestFreestandingProgramLibrary(t *testing.T) {
	unit := TranslationUnit{Source: freestandingLibraryProbe, Options: SourceOptions{IncludeFS: StandardHeaders()}}
	for _, entry := range []struct {
		name       string
		convention abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(entry.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{unit}, compile.TargetSpec{}, entry.convention)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = p.Close() })
			assertProgramResult(t, p, "entry", 0)
			for _, name := range []string{"memccpy", "memcpy", "strlen", "memset_explicit"} {
				if _, err := p.CEntryAddress(name); err != nil {
					t.Errorf("expected a bundled %s definition: %v", name, err)
				}
			}
			if _, err := p.CEntryAddress("free_sized"); err == nil {
				t.Error("unused free_sized declaration pulled in the hosted allocator fallback")
			}
		})
	}
}

func TestFreestandingLibraryHeadersNeedNoLibcProbe(t *testing.T) {
	unit, err := translateIntUnit(TranslationUnit{
		Source: freestandingLibraryProbe, Options: SourceOptions{IncludeFS: StandardHeaders()},
	})
	if err != nil {
		t.Fatal(err)
	}
	lookup := func(name string) (uintptr, error) {
		t.Errorf("unexpected libc probe for %s", name)
		return 1, nil
	}
	if _, err := appendStandardLibraryC23([]*frontend.IntTranslationUnit{unit}, NativeSymbols{}, runtime.GOARCH, lookup); err != nil {
		t.Fatal(err)
	}
}

func TestFreestandingProgramStringOverride(t *testing.T) {
	const implementation = `
unsigned long overridden_strlen(const char *s) { return 42; }
`
	provider, err := CompileProgram([]TranslationUnit{{Source: implementation}}, compile.TargetSpec{}, abi.C)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	address, err := provider.CEntryAddress("overridden_strlen")
	if err != nil {
		t.Fatal(err)
	}
	const source = `
#include <string.h>
static size_t (*length)(const char *) = strlen;
int entry(void) { return memcmp("x", "x", 1) == 0 ? length("x") : 0; }
`
	unit := TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}
	symbols := NativeSymbols{Functions: map[string]uintptr{"strlen": address}}
	p, err := CompileProgramWithSymbols([]TranslationUnit{unit}, compile.TargetSpec{}, abi.Go, symbols)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	assertProgramResult(t, p, "entry", 42)
	if _, err := p.CEntryAddress("memcmp"); err != nil {
		t.Errorf("expected a bundled memcmp definition: %v", err)
	}
}

func TestFreestandingLibraryObject(t *testing.T) {
	unit := TranslationUnit{Source: freestandingLibraryProbe, Options: SourceOptions{IncludeFS: StandardHeaders(), Hosted: false}}
	object, err := EmitObject(unit, compile.TargetSpec{}, abi.C)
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
	dir := t.TempDir()
	path := filepath.Join(dir, "library.o")
	if err := os.WriteFile(path, object, 0600); err != nil {
		t.Fatal(err)
	}
	// The fixture links with -nostdlib, then invokes entry through a tiny main.
	caller := filepath.Join(dir, "main.c")
	if err := os.WriteFile(caller, []byte("extern int entry(void); int main(void) { return entry(); }\n"), 0600); err != nil {
		t.Fatal(err)
	}
	linkObjectFixtures(t, dir, caller, path)
}

func TestFreestandingLibraryGoAssembly(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			unit := TranslationUnit{Source: freestandingLibraryProbe, Options: SourceOptions{IncludeFS: StandardHeaders(), Hosted: false}}
			decl, asm, err := EmitGoAssembly(unit, compile.TargetSpec{Architecture: arch}, "main", "Entry")
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			writeSysoCaller(t, dir, "package main\nfunc main() { if got := Entry(); got != 0 { panic(got) } }\n")
			for name, body := range map[string]string{
				"entry.go":             decl,
				"entry_" + arch + ".s": asm,
			} {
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
			if arch != runtime.GOARCH {
				if emulator, err := exec.LookPath("qemu-" + map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[arch]); err == nil {
					sysroot := os.Getenv("QEMU_LD_PREFIX")
					if sysroot == "" {
						sysroot = "/"
					}
					if err := linuxelf.ValidateSysrootTarget(sysroot, arch); err != nil {
						t.Logf("cross-compiled Go caller; emulator sysroot unavailable: %v", err)
						return
					}
					cmd := exec.Command(emulator, filepath.Join(dir, "fixture"))
					if output, err := cmd.CombinedOutput(); err != nil {
						t.Fatalf("emulated Go caller: %v\n%s", err, output)
					}
				}
			}
		})
	}
}

func TestFreestandingLibrarySyso(t *testing.T) {
	dir := t.TempDir()
	native := filepath.Join(dir, "native")
	unit := TranslationUnit{
		Source:  freestandingLibraryProbe + "\nextern \"Go\" int Check(void) { return entry(); }\n",
		Options: SourceOptions{IncludeFS: StandardHeaders()},
	}
	options := SysoOptions{Output: native, Package: "native", Sysroot: sysoTestSysroot(t)}
	if err := EmitSysoPackage(t.Context(), unit, compile.TargetSpec{}, options); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(native, "*.syso"))
	if err != nil || len(files) == 0 {
		t.Fatalf("Bao output contains no .syso files: %v", err)
	}
	runSysoCaller(t, dir, `package main
import "fixture/native"
func main() { if got := native.Check(); got != 0 { panic(got) } }
`)
}
