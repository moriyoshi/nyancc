//go:build linux && amd64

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

// The entire mixed aggregate must spill if either register bank is exhausted;
// a subsequent scalar still uses the other bank. Test both directions against
// a separately compiled C implementation, including va_arg and returns.
func TestSysVMixedBoundaryNativeInterop(t *testing.T) {
	requireJITHost(t)
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("C compiler unavailable")
	}
	machine, err := exec.Command(cc, "-dumpmachine").Output()
	if err != nil || !strings.HasPrefix(string(machine), "x86_64") {
		t.Skipf("C compiler target %q is unavailable or unsuitable: %v", strings.TrimSpace(string(machine)), err)
	}
	const common = `
struct M { double x; long y; };
typedef int (*gp_fn)(long,long,long,long,long,long,struct M,double);
typedef int (*fp_fn)(double,double,double,double,double,double,double,double,struct M,long);
typedef int (*gp_var)(long,long,long,long,long,long,...);
typedef int (*fp_var)(double,double,double,double,double,double,double,double,...);
#define GP long a,long b,long c,long d,long e,long f
#define FP double a,double b,double c,double d,double e,double f,double g,double h
#define GARGS 1L,2L,3L,4L,5L,6L
#define FARGS 1.,2.,3.,4.,5.,6.,7.,8.
`
	const native = `
#define va_list __builtin_va_list
#define va_start __builtin_va_start
#define va_arg __builtin_va_arg
#define va_end __builtin_va_end
` + common + `
int native_gp(GP, struct M m, double tail) { return f==6 && m.x==12 && m.y==34 && tail==56; }
int native_fp(FP, struct M m, long tail) { return h==8 && m.x==12 && m.y==34 && tail==56; }
int native_gp_var(GP, ...) { va_list ap; va_start(ap,f); struct M m=va_arg(ap,struct M); double tail=va_arg(ap,double); va_end(ap); return f==6 && m.x==12 && m.y==34 && tail==56; }
int native_fp_var(FP, ...) { va_list ap; va_start(ap,h); struct M m=va_arg(ap,struct M); long tail=va_arg(ap,long); va_end(ap); return h==8 && m.x==12 && m.y==34 && tail==56; }
int native_call_gp(gp_fn f) { struct M m={12,34}; return f(GARGS,m,56.); }
int native_call_fp(fp_fn f) { struct M m={12,34}; return f(FARGS,m,56L); }
int native_call_gp_var(gp_var f) { struct M m={12,34}; return f(GARGS,m,56.); }
int native_call_fp_var(fp_var f) { struct M m={12,34}; return f(FARGS,m,56L); }
struct M native_return(GP, struct M m, double tail) { m.x+=tail; m.y+=f; return m; }
int native_call_return(struct M (*f)(GP, struct M, double)) { struct M m={12,34}; m=f(GARGS,m,56.); return m.x==68 && m.y==40; }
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
	for _, name := range []string{"native_gp", "native_fp", "native_gp_var", "native_fp_var", "native_call_gp", "native_call_fp", "native_call_gp_var", "native_call_fp_var", "native_return", "native_call_return"} {
		symbols[name], err = purego.Dlsym(lib, name)
		if err != nil {
			t.Fatal(err)
		}
	}
	const source = `
#include <stdarg.h>
` + common + `
extern int native_gp(GP,struct M,double), native_fp(FP,struct M,long);
extern int native_gp_var(GP,...), native_fp_var(FP,...);
extern int native_call_gp(gp_fn), native_call_fp(fp_fn), native_call_gp_var(gp_var), native_call_fp_var(fp_var);
extern struct M native_return(GP,struct M,double);
extern int native_call_return(struct M (*)(GP,struct M,double));
int jit_gp(GP, struct M m, double tail) { return f==6 && m.x==12 && m.y==34 && tail==56; }
int jit_fp(FP, struct M m, long tail) { return h==8 && m.x==12 && m.y==34 && tail==56; }
int jit_gp_var(GP, ...) { va_list ap; va_start(ap); struct M m=va_arg(ap,struct M); double tail=va_arg(ap,double); va_end(ap); return f==6 && m.x==12 && m.y==34 && tail==56; }
int jit_fp_var(FP, ...) { va_list ap; va_start(ap); struct M m=va_arg(ap,struct M); long tail=va_arg(ap,long); va_end(ap); return h==8 && m.x==12 && m.y==34 && tail==56; }
struct M jit_return(GP, struct M m, double tail) { m.x+=tail; m.y+=f; return m; }
int test_gp(void) { struct M m={12,34}; return native_gp(GARGS,m,56.); }
int test_fp(void) { struct M m={12,34}; return native_fp(FARGS,m,56L); }
int test_gp_var(void) { struct M m={12,34}; return native_gp_var(GARGS,m,56.); }
int test_fp_var(void) { struct M m={12,34}; return native_fp_var(FARGS,m,56L); }
int test_callback_gp(void) { return native_call_gp(jit_gp); }
int test_callback_fp(void) { return native_call_fp(jit_fp); }
int test_callback_gp_var(void) { return native_call_gp_var(jit_gp_var); }
int test_callback_fp_var(void) { return native_call_fp_var(jit_fp_var); }
int test_return(void) { struct M m={12,34}; m=native_return(GARGS,m,56.); return m.x==68 && m.y==40; }
int test_callback_return(void) { return native_call_return(jit_return); }
`
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, tc.flavor, NativeSymbols{Functions: symbols})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			for _, name := range []string{"test_gp", "test_fp", "test_gp_var", "test_fp_var", "test_callback_gp", "test_callback_fp", "test_callback_gp_var", "test_callback_fp_var", "test_return", "test_callback_return"} {
				t.Run(name, func(t *testing.T) { assertProgramResult(t, p, name, 1) })
			}
		})
	}
}
