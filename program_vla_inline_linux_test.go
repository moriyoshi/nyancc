//go:build linux

package nyancc

import (
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

// Small VLAs and alloca blocks live in the frame (lower_vla.go: vlaInlineBytes,
// allocaArenaBytes): the allocator hooks must not be called for them, and the
// larger blocks, the over-aligned ones and the ones after the arena is full
// must still come from, and go back to, the allocator.
func TestSmallBlocksUseTheFrame(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	libc, err := purego.Dlopen("libc.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Skipf("GNU libc unavailable: %v", err)
	}
	defer purego.Dlclose(libc)
	functions := make(map[string]uintptr)
	for _, name := range []string{"posix_memalign", "free"} {
		addr, err := purego.Dlsym(libc, name)
		if err != nil {
			t.Fatal(err)
		}
		functions[name] = addr
	}
	// frees counts every call, a null one too, so a release of a frame block
	// (which the code skips) cannot hide.
	provider, err := CompileProgramWithSymbols([]TranslationUnit{{Source: `
int posix_memalign(void **, unsigned long, unsigned long);
void free(void *);
static int allocations, frees, live;
int tracked_alloc(void **out, unsigned long align, unsigned long bytes) {
    int result = posix_memalign(out, align, bytes);
    if (!result) { ++allocations; ++live; }
    return result;
}
void tracked_free(void *p) { ++frees; if (p) { --live; *(long *)p = -1; } free(p); }
int allocated(void) { return allocations; }
int freed(void) { return frees; }
int outstanding(void) { return live; }
void tracked_abort(void) { }
`}}, compile.TargetSpec{}, abi.C, NativeSymbols{Functions: functions})
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Close()
	for _, hook := range []struct{ key, name string }{
		{"c:vla:posix_memalign", "tracked_alloc"}, {"c:vla:free", "tracked_free"}, {"c:vla:abort", "tracked_abort"},
	} {
		addr, err := provider.native.codes[provider.exports[hook.name]].EntryAddress()
		if err != nil {
			t.Fatal(err)
		}
		functions[hook.key] = addr
	}
	const source = `
#include <alloca.h>
#include <setjmp.h>
#include <stdunwind.h>
unwind_tag(int) E;
/* two live VLAs of one scope do not overlap, a loop reuses its buffer */
int vla_pair(int n) {
    int a[n], b[n];
    for (int i = 0; i < n; ++i) { a[i] = i; b[i] = 100 + i; }
    long s = 0;
    for (int i = 0; i < n; ++i) s += b[i] - a[i];
    return s == 100L * n;
}
int vla_loop(int n) {
    long s = 0;
    for (int r = 0; r < 50; ++r) {
        int a[n + r % 3];
        for (int i = 0; i < n; ++i) a[i] = r + i;
        s += a[n - 1];
    }
    return s == 50L * (n - 1) + 49 * 50 / 2;
}
int vla_goto(int n) {
    int i = 0;
again:
    { char a[n]; a[0] = ++i; if (a[0] < 6) goto again; }
    return i == 6;
}
static int fill_dirty(int n) { char a[n]; for (int i = 0; i < n; ++i) a[i] = 0x55; return a[0]; }
int vla_zero_init(int n) {
    fill_dirty(n);
    int a[n] = {};
    for (int i = 0; i < n; ++i) if (a[i]) return 0;
    return 1;
}
static int nest(int n) { if (!n) return 0; int a[8]; int b[n]; b[0] = n; a[0] = 1; return nest(n - 1) + b[0]; }
int vla_recursion(int n) { return nest(n) == n * (n + 1) / 2; }
int vla_align16(int n) { alignas(16) char a[n]; return (unsigned long)a % 16 == 0; }
int vla_align64(int n) { alignas(64) char a[n]; a[0] = 1; return (unsigned long)a % 64 == 0; }
static jmp_buf env;
static void jumper(int n) { char a[n]; a[0] = 1; longjmp(env, 1); }
int vla_longjmp(int n) { if (setjmp(env) == 0) { jumper(n); return 0; } return 1; }
static void thrower(int n) { char a[n]; a[0] = 1; long *p = alloca(n); p[0] = 1; raise(&E, n); }
int raising(int n) { int c = 0; try { thrower(n); } catch (&E, int v) { c = v; } return c == n; }
int alloca_many(int n) {
    /* 4 blocks of 64 bytes each carved from the arena, distinct and intact */
    long *p[4];
    for (int i = 0; i < 4; ++i) { p[i] = alloca(64); for (int j = 0; j < 8; ++j) p[i][j] = i * 8 + j; }
    for (int i = 0; i < 4; ++i) for (int j = 0; j < 8; ++j) if (p[i][j] != i * 8 + j) return 0;
    return (unsigned long)p[0] % 16 == 0 && p[0] != p[1] && p[1] != p[2];
}
int alloca_aligned(int n) {
    void *a = alloca(1), *b = __builtin_alloca_with_align(33, 512), *c = alloca(1);
    return (unsigned long)b % 64 == 0 && (unsigned long)a % 16 == 0 && (unsigned long)c % 16 == 0 &&
        a != b && b != c && a != c;
}
int alloca_spill(int n) {
    /* the arena (512 bytes) fills after four 128-byte blocks and the rest come from the allocator */
    long *p[10];
    for (int i = 0; i < 10; ++i) { p[i] = alloca(128); p[i][0] = i; p[i][15] = -i; }
    for (int i = 0; i < 10; ++i) if (p[i][0] != i || p[i][15] != -i) return 0;
    return 1;
}
int alloca_loop(int n) {
    long s = 0;
    for (int i = 0; i < 100; ++i) { long *p = alloca(24); p[0] = i; s += p[0]; }
    return s == 99 * 100 / 2;
}
static void shallow(int n) { long *p = alloca(24); p[0] = n; longjmp(env, 1); }
int alloca_longjmp(int n) { if (setjmp(env) == 0) { shallow(n); return 0; } return 1; }
int boundary(int n) { char a[n]; a[0] = 1; char *p = alloca(n); p[0] = 1; return 1; }
`
	unit := TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders(), GNU: true, Hosted: true}}
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgramWithSymbols([]TranslationUnit{unit}, compile.TargetSpec{}, tc.abi, NativeSymbols{Functions: functions})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			count := func(name string) int32 {
				t.Helper()
				v, err := provider.Call(name)
				if err != nil {
					t.Fatal(err)
				}
				return int32(v)
			}
			// Each case: the program function, its argument, and how many
			// allocator calls it makes (0: all in the frame).
			for _, tc := range []struct {
				name   string
				arg    uintptr
				allocs int32
			}{
				{"vla_pair", 8, 0}, {"vla_loop", 8, 0}, {"vla_goto", 8, 0}, {"vla_zero_init", 16, 0},
				{"vla_recursion", 40, 0}, {"vla_align16", 8, 0}, {"raising", 8, 0},
				{"alloca_many", 0, 0}, {"alloca_aligned", 0, 0}, {"alloca_longjmp", 0, 0},
				{"boundary", 256, 0},
				// Past the buffer or the arena: the allocator, and released.
				{"boundary", 257, 1}, {"vla_align64", 8, 1}, {"vla_pair", 100, 2}, {"alloca_spill", 0, 7},
				// 48 bytes a block: ten fill the arena, the other ninety spill.
				{"alloca_loop", 0, 90}, {"raising", 600, 2},
			} {
				t.Run(tc.name, func(t *testing.T) {
					allocs, frees, live := count("allocated"), count("freed"), count("outstanding")
					assertProgramResult(t, p, tc.name, 1, tc.arg)
					if got := count("allocated") - allocs; got != tc.allocs {
						t.Fatalf("%s(%d): %d allocator calls, want %d", tc.name, tc.arg, got, tc.allocs)
					}
					if got := count("freed") - frees; got != tc.allocs {
						t.Fatalf("%s(%d): %d release calls, want %d", tc.name, tc.arg, got, tc.allocs)
					}
					if now := count("outstanding"); now != live {
						t.Fatalf("%d heap blocks outstanding, was %d", now, live)
					}
				})
			}
			// A plain longjmp leaks heap blocks (documented) but nothing small.
			t.Run("longjmp_semantics", func(t *testing.T) {
				before := count("outstanding")
				assertProgramResult(t, p, "vla_longjmp", 1, 8)
				assertProgramResult(t, p, "alloca_longjmp", 1, 0)
				if count("outstanding") != before {
					t.Fatal("small blocks leaked through longjmp")
				}
				assertProgramResult(t, p, "vla_longjmp", 1, 600)
				if count("outstanding") != before+1 {
					t.Fatal("a heap-backed VLA skipped by longjmp is expected to leak")
				}
			})
		})
	}
}
