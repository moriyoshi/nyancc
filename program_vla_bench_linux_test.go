//go:build linux

package nyancc

import (
	"fmt"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

// BenchmarkAutomaticStorage compares a stack array, a VLA and alloca of the
// same size in a function called in a loop (go test -bench AutomaticStorage).
// "small" blocks live in the frame; "large" ones (above the 256 and 512 byte
// limits of lower_vla.go) take the allocator, a private mmap helper in the
// freestanding rows and libc's posix_memalign in the hosted ones.
func BenchmarkAutomaticStorage(b *testing.B) {
	requireJITHost(b)
	const source = `
#include <alloca.h>
__attribute__((noinline)) static int array(int n) { volatile int a[16]; a[0] = n; a[15] = 1; return a[0] + a[15]; }
__attribute__((noinline)) static int vla(int n) { int a[n]; a[0] = n; a[n - 1] = 1; return a[0] + a[n - 1]; }
__attribute__((noinline)) static int stack(int n) { int *a = alloca(n * 4); a[0] = n; a[n - 1] = 1; return a[0] + a[n - 1]; }
long run_array(int n, long iters) { long s = 0; for (long i = 0; i < iters; ++i) s += array(n); return s; }
long run_vla(int n, long iters) { long s = 0; for (long i = 0; i < iters; ++i) s += vla(n); return s; }
long run_alloca(int n, long iters) { long s = 0; for (long i = 0; i < iters; ++i) s += stack(n); return s; }
`
	symbols := NativeSymbols{}
	for _, hosted := range []bool{false, true} {
		mode := "freestanding"
		if hosted {
			mode = "hosted"
		}
		unit := TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders(), GNU: true, Hosted: hosted}}
		p, err := CompileProgramWithSymbols([]TranslationUnit{unit}, compile.TargetSpec{}, abi.C, symbols)
		if err != nil {
			b.Fatal(err)
		}
		defer p.Close()
		for _, kind := range []string{"array", "vla", "alloca"} {
			for _, size := range []struct {
				name string
				n    uintptr
			}{{"small", 16}, {"large", 1024}} {
				if kind == "array" && size.name == "large" {
					continue
				}
				b.Run(fmt.Sprintf("%s/%s/%s", mode, kind, size.name), func(b *testing.B) {
					if _, err := p.Call("run_"+kind, size.n, uintptr(b.N)); err != nil {
						b.Fatal(err)
					}
				})
			}
		}
	}
}
