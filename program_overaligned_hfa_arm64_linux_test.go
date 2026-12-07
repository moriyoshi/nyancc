//go:build linux && arm64

package nyancc

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestOveralignedHFANativeInterop(t *testing.T) {
	requireJITHost(t)
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("C compiler unavailable")
	}
	machine, err := exec.Command(cc, "-dumpmachine").Output()
	if err != nil || !strings.HasPrefix(string(machine), "aarch64") {
		t.Skipf("C compiler target %q is unavailable or unsuitable: %v", strings.TrimSpace(string(machine)), err)
	}
	const native = `
#include <stdarg.h>
struct Q { _Alignas(32) long double x; long double y; };
typedef int (*cb)(double,double,double,double,double,double,double,double,long,long,long,long,long,long,long,long,long,struct Q);
typedef int (*vacb)(double,double,double,double,double,double,double,double,long,long,long,long,long,long,long,long,long,...);
int native_direct(struct Q q) { return q.x==2 && q.y==3; }
int native_direct_callback(int (*f)(struct Q)) { struct Q q={2,3}; return f(q); }
int native_spill(double a,double b,double c,double d,double e,double f,double g,double h,long i,long j,long k,long l,long m,long n,long o,long p,long q,struct Q s) { return s.x==2 && s.y==3 && q==9; }
int native_callback(cb f) { struct Q q={2,3}; return f(0,0,0,0,0,0,0,0,1,2,3,4,5,6,7,8,9,q); }
int native_variadic(double a,double b,double c,double d,double e,double f,double g,double h,long i,long j,long k,long l,long m,long n,long o,long p,long q,...) { va_list ap; va_start(ap,q); struct Q s=va_arg(ap,struct Q); va_end(ap); return s.x==2 && s.y==3 && q==9; }
int native_variadic_callback(vacb f) {
    struct Q q = {2, 3};
    return f(0., 0., 0., 0., 0., 0., 0., 0., 1L, 2L, 3L, 4L, 5L, 6L, 7L, 8L, 9L, q, 10L);
}
`
	dir := t.TempDir()
	src, so := filepath.Join(dir, "fixture.c"), filepath.Join(dir, "fixture.so")
	if err := os.WriteFile(src, []byte(native), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(cc, "-std=c11", "-O2", "-shared", "-fPIC", "-o", so, src).CombinedOutput(); err != nil {
		t.Fatalf("compile native fixture: %v\n%s", err, out)
	}
	lib, err := purego.Dlopen(so, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Fatal(err)
	}
	defer purego.Dlclose(lib)
	symbols := map[string]uintptr{}
	for _, name := range []string{"native_direct", "native_direct_callback", "native_spill", "native_callback", "native_variadic", "native_variadic_callback"} {
		symbols[name], err = purego.Dlsym(lib, name)
		if err != nil {
			t.Fatal(err)
		}
	}
	const source = `
#include <stdarg.h>
struct Q { alignas(32) long double x; long double y; };
typedef int (*cb)(double,double,double,double,double,double,double,double,long,long,long,long,long,long,long,long,long,struct Q);
typedef int (*vacb)(double,double,double,double,double,double,double,double,long,long,long,long,long,long,long,long,long,...);
extern int native_direct(struct Q);
extern int native_direct_callback(int (*)(struct Q));
int direct_callback(struct Q q) { return q.x==2 && q.y==3; }
extern int native_spill(double,double,double,double,double,double,double,double,long,long,long,long,long,long,long,long,long,struct Q);
extern int native_callback(cb);
extern int native_variadic(double,double,double,double,double,double,double,double,long,long,long,long,long,long,long,long,long,...);
extern int native_variadic_callback(vacb);
int callback(double a,double b,double c,double d,double e,double f,double g,double h,long i,long j,long k,long l,long m,long n,long o,long p,long q,struct Q s) { return s.x==2 && s.y==3 && q==9; }
int variadic_callback(double a,double b,double c,double d,double e,double f,double g,double h,long i,long j,long k,long l,long m,long n,long o,long p,long q,...) {
    va_list ap;
    va_start(ap);
    struct Q s = va_arg(ap, struct Q);
    long last = va_arg(ap, long);
    va_end(ap);
    return s.x == 2 && s.y == 3 && q == 9 && last == 10;
}
int generated(void) {
    struct Q q = {2, 3};
    return native_direct(q) && native_direct_callback(direct_callback) &&
        native_spill(0,0,0,0,0,0,0,0,1,2,3,4,5,6,7,8,9,q) && native_callback(callback) &&
        native_variadic(0,0,0,0,0,0,0,0,1,2,3,4,5,6,7,8,9,q) && native_variadic_callback(variadic_callback);
}
`
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, flavor, NativeSymbols{Functions: symbols})
		if err != nil {
			t.Fatal(err)
		}
		assertProgramResult(t, p, "generated", 1)
		p.Close()
	}
}
