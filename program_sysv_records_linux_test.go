//go:build linux && amd64

package nyancc

import (
	"runtime"
	"structs"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestSysVNativeRecordCalls(t *testing.T) {
	requireJITHost(t)
	libc, err := purego.Dlopen("libc.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Skipf("GNU libc unavailable: %v", err)
	}
	defer purego.Dlclose(libc)
	ldiv, err := purego.Dlsym(libc, "ldiv")
	if err != nil {
		t.Fatal(err)
	}
	const source = `
struct Mixed { double x; long y; };
struct Big { long a; long b; long c; };
struct Mixed mixed(struct Mixed x, long n) { x.x = x.x + 1.5; x.y = x.y + n; return x; }
struct Big big(struct Big x, long n) { x.a = x.a + n; x.b = x.b + 2; x.c = x.c + 3; return x; }
typedef struct { long quot; long rem; } Div;
extern Div ldiv(long, long);
int call_ldiv(void) { Div d = ldiv(143, 10); return d.quot + d.rem; }
`
	type mixed struct {
		_ structs.HostLayout
		X float64
		Y int64
	}
	type big struct {
		_       structs.HostLayout
		A, B, C int64
	}
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, tc.flavor, NativeSymbols{Functions: map[string]uintptr{"ldiv": ldiv}})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "call_ldiv", 17)
			addr, err := p.native.codes["mixed"].EntryAddress()
			if err != nil {
				t.Fatal(err)
			}
			var callMixed func(mixed, int64) mixed
			purego.RegisterFunc(&callMixed, addr)
			if got, want := callMixed(mixed{X: 2.25, Y: 37}, 5), (mixed{X: 3.75, Y: 42}); got != want {
				t.Fatalf("mixed: got %+v, want %+v", got, want)
			}
			addr, err = p.native.codes["big"].EntryAddress()
			if err != nil {
				t.Fatal(err)
			}
			var callBig func(big, int64) big
			purego.RegisterFunc(&callBig, addr)
			if got, want := callBig(big{A: 10, B: 20, C: 30}, 7), (big{A: 17, B: 22, C: 33}); got != want {
				t.Fatalf("big: got %+v, want %+v", got, want)
			}
			runtime.KeepAlive(p)
		})
	}
}
