//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestOveralignedAggregateCalls(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	libc, err := purego.Dlopen("libc.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Skipf("GNU libc unavailable: %v", err)
	}
	defer purego.Dlclose(libc)
	qsort, err := purego.Dlsym(libc, "qsort")
	if err != nil {
		t.Fatal(err)
	}
	const source = `
#include <stdarg.h>
#include <stddef.h>
#include <stdint.h>
struct A { alignas(32) long x; long y; };
struct B { alignas(64) long x; long y; };
union U { alignas(64) long x; char bytes[8]; };
struct Outer { char c; union U u; char d; };
static_assert(alignof(struct A) == 32 && sizeof(struct A) == 32);
static_assert(alignof(struct B) == 64 && sizeof(struct B) == 64);
static_assert(alignof(union U) == 64 && sizeof(union U) == 64);
static_assert(offsetof(struct Outer, u) == 64 && offsetof(struct Outer, d) == 128);
static_assert(sizeof(struct Outer) == 192 && alignof(struct Outer) == 64);

struct B change(struct B b, long n) {
    if ((uintptr_t)&b.x % 64) b.x = -1000;
    b.x += n;
    return b;
}

long mixed(long a, struct A x, long b, struct B y, long c, struct A z, long d) {
    if ((uintptr_t)&x.x % 32 || (uintptr_t)&y.x % 64 || (uintptr_t)&z.x % 32) return -1;
    return a + x.x + x.y + b + y.x + y.y + c + z.x + z.y + d;
}
long varying(long first, ...) {
    va_list ap; va_start(ap);
    struct A a = va_arg(ap, struct A);
    struct B b = va_arg(ap, struct B);
    struct A c = va_arg(ap, struct A);
    long last = va_arg(ap, long);
    va_end(ap);
    if ((uintptr_t)&a.x % 32 || (uintptr_t)&b.x % 64 || (uintptr_t)&c.x % 32) return -1;
    return first + a.x + a.y + b.x + b.y + c.x + c.y + last;
}
extern void qsort(void *, size_t, size_t, int (*)(const void *, const void *));
static int compare(const void *p, const void *q) {
    struct A a = {2, 3}, c = {8, 9}; struct B b = {5, 6};
    long n = mixed(1, a, 4, b, 7, c, 10);
    return n == 55 ? *(const int *)p - *(const int *)q : 0;
}
int generated(void) {
    struct A a = {2, 3}, c = {8, 9}; struct B b = {5, 6};
    struct B result = change(b, 37);
    int values[3] = {3, 1, 2};
    qsort(values, 3, sizeof(int), compare);
    return mixed(1, a, 4, b, 7, c, 10) == 55 &&
        varying(1, a, b, c, 10L) == 44 &&
        result.x == 42 && result.y == 6 && b.x == 5 &&
        values[0] == 1 && values[1] == 2 && values[2] == 3;
}
`
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, tc.flavor, NativeSymbols{Functions: map[string]uintptr{"qsort": qsort}})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "generated", 1)
			var input, output [64]byte
			binary.LittleEndian.PutUint64(input[:], 5)
			binary.LittleEndian.PutUint64(input[8:], 6)
			_, err = p.CallWithRecords("change", output[:], []RecordCallArgument{{Record: input[:]}, {Word: 37}})
			if err != nil || binary.LittleEndian.Uint64(output[:]) != 42 || binary.LittleEndian.Uint64(output[8:]) != 6 || binary.LittleEndian.Uint64(input[:]) != 5 {
				t.Fatalf("change returned %x, %v, input %x", output, err, input)
			}
		})
	}
}

func TestOveralignedNativeInterop(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("C compiler unavailable")
	}
	machine, err := exec.Command(cc, "-dumpmachine").Output()
	if err != nil {
		t.Skipf("cannot determine C compiler target: %v", err)
	}
	if (runtime.GOARCH == "amd64" && !strings.HasPrefix(string(machine), "x86_64")) ||
		(runtime.GOARCH == "arm64" && !strings.HasPrefix(string(machine), "aarch64")) {
		t.Skipf("C compiler targets %s, not %s", strings.TrimSpace(string(machine)), runtime.GOARCH)
	}
	const nativeSource = `
struct B { _Alignas(64) long x; long y; };
long native_round(long n, struct B b, struct B (*callback)(struct B, long)) {
    struct B result = callback(b, n);
    return result.x == 42 && result.y == 6 && b.x == 5;
}
`
	dir := t.TempDir()
	cfile, libfile := filepath.Join(dir, "fixture.c"), filepath.Join(dir, "fixture.so")
	if err := os.WriteFile(cfile, []byte(nativeSource), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(cc, "-std=c11", "-shared", "-fPIC", "-o", libfile, cfile).CombinedOutput(); err != nil {
		t.Fatalf("compile native fixture: %v\n%s", err, out)
	}
	lib, err := purego.Dlopen(libfile, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Fatal(err)
	}
	defer purego.Dlclose(lib)
	addr, err := purego.Dlsym(lib, "native_round")
	if err != nil {
		t.Fatal(err)
	}
	const source = `
struct B { alignas(64) long x; long y; };
struct B change(struct B b, long n) { b.x += n; return b; }
extern long native_round(long, struct B, struct B (*)(struct B, long));
long generated(void) { struct B b = {5, 6}; return native_round(37, b, change); }
`
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, tc.flavor, NativeSymbols{Functions: map[string]uintptr{"native_round": addr}})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "generated", 1)
		})
	}
}
