//go:build linux && arm64

package nyancc

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestARM64AggregateRegisterBoundaryNativeInterop(t *testing.T) {
	requireJITHost(t)
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("C compiler unavailable")
	}
	const common = `
 struct Pair { long x,y; }; struct H { double x,y; };
 typedef int (*cb)(long,long,long,long,long,long,long,struct Pair,long,double,double,double,double,double,double,double,struct H,double);
 int check(long a,long b,long c,long d,long e,long f,long g,struct Pair p,long tail,double h,double i,double j,double k,double l,double m,double n,struct H q,double end) {
 return a==1 && b==2 && c==3 && d==4 && e==5 && f==6 && g==7 && p.x==8 && p.y==9 && tail==10 && h==11 && i==12 && j==13 && k==14 && l==15 && m==16 && n==17 && q.x==18 && q.y==19 && end==20;
 }
 `
	const native = common + `
 int native_callback(cb f) { struct Pair p={8,9}; struct H q={18,19}; return f(1,2,3,4,5,6,7,p,10,11,12,13,14,15,16,17,q,20); }
 `
	dir := t.TempDir()
	src := filepath.Join(dir, "fixture.c")
	so := filepath.Join(dir, "fixture.so")
	if err := os.WriteFile(src, []byte(native), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(cc, "-std=c11", "-O2", "-shared", "-fPIC", "-o", so, src).CombinedOutput(); err != nil {
		t.Fatalf("compile fixture: %v\n%s", err, out)
	}
	lib, err := purego.Dlopen(so, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Fatal(err)
	}
	defer purego.Dlclose(lib)
	symbols := map[string]uintptr{}
	for _, name := range []string{"check", "native_callback"} {
		symbols[name], err = purego.Dlsym(lib, name)
		if err != nil {
			t.Fatal(err)
		}
	}
	const source = `
 struct Pair { long x,y; }; struct H { double x,y; };
 typedef int (*cb)(long,long,long,long,long,long,long,struct Pair,long,double,double,double,double,double,double,double,struct H,double);
 extern int check(long,long,long,long,long,long,long,struct Pair,long,double,double,double,double,double,double,double,struct H,double);
 extern int native_callback(cb);
 int callback(long a,long b,long c,long d,long e,long f,long g,struct Pair p,long tail,double h,double i,double j,double k,double l,double m,double n,struct H q,double end) {
 return a==1 && b==2 && c==3 && d==4 && e==5 && f==6 && g==7 && p.x==8 && p.y==9 && tail==10 && h==11 && i==12 && j==13 && k==14 && l==15 && m==16 && n==17 && q.x==18 && q.y==19 && end==20;
 }
 int generated(void) { struct Pair p={8,9}; struct H q={18,19}; return check(1,2,3,4,5,6,7,p,10,11,12,13,14,15,16,17,q,20) && native_callback(callback); }
`
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		t.Run(map[abi.Flavor]string{abi.C: "C", abi.Go: "Go"}[flavor], func(t *testing.T) {
			p, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, flavor, NativeSymbols{Functions: symbols})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "generated", 1)
		})
	}
}
