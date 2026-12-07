//go:build linux

package nyancc

import (
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestAutomaticVariableLengthArrays(t *testing.T) {
	requireJITHost(t)
	libc, err := purego.Dlopen("libc.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Skipf("GNU libc unavailable: %v", err)
	}
	defer purego.Dlclose(libc)
	symbols := NativeSymbols{Functions: make(map[string]uintptr)}
	for _, name := range []string{"malloc", "free"} {
		addr, err := purego.Dlsym(libc, name)
		if err != nil {
			t.Fatal(err)
		}
		symbols.Functions[name] = addr
	}
	const source = `
typedef unsigned long size_t;
void *malloc(size_t);
void free(void *);
static void *(*allocate)(size_t) = malloc;
static void (*release)(void *) = free;
static int global = 37;

int dimensions(int n) {
    int m = n + 1;
    int a[n][m];
    for (int i = 0; i < n; ++i)
        for (int j = 0; j < m; ++j) a[i][j] = i * 10 + j;
    int (*row)[m] = a;
    int ok = sizeof a == (unsigned long)n * m * sizeof(int) &&
        sizeof a[0] == (unsigned long)m * sizeof(int) &&
        row[n-1][m-1] == (n-1)*10+m-1;
    { int b[m][n]; b[m-1][n-1] = a[n-1][m-1];
      ok = ok && b[m-1][n-1] == (n-1)*10+m-1; }
    return ok;
}
int empty_init(int n) {
    int a[n][n+1] = {};
    for (int i = 0; i < n; ++i)
        for (int j = 0; j <= n; ++j) if (a[i][j]) return 0;
    return 1;
}
int bounds_once(int n) {
    int x = 0, y = 0;
    int a[(++x, n)][(++y, n+1)];
    unsigned long bytes = sizeof a;
    a[n-1][n] = 42;
    return x == 1 && y == 1 && bytes == (unsigned long)n*(n+1)*sizeof(int) &&
        sizeof a == bytes && x == 1 && y == 1 && a[n-1][n] == 42;
}
int alignment(int n) {
    alignas(64) int a[n];
    alignas(32) int b[n+1];
    a[n-1] = 20; b[n] = 22;
    return (unsigned long)a % 64 == 0 && (unsigned long)b % 32 == 0 &&
        a[n-1] + b[n] == 42;
}
static int recursive(int n) {
    if (!n) return 0;
    int a[n]; a[0] = n;
    int total = recursive(n-1);
    return a[0] + total;
}
int control(int n) {
    int sum = 0;
    for (int i = 0; i < n; ++i) {
        int a[i+1]; a[0] = i;
        if (i == 1) continue;
        if (i == 4) break;
        sum += a[0];
    }
    int i = 0;
again:
    { int b[n+i]; b[0] = ++i; sum += b[0];
      if (i < 3) goto again; }
    return sum == 11 && recursive(4) == 10;
}
int library(int n) {
    int a[n];
    int *p = allocate(sizeof a);
    if (!p) return 0;
    a[n-1] = global;
    p[n-1] = a[n-1] + 5;
    int result = p[n-1];
    release(p);
    return result == 42;
}
`
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, tc.abi, symbols)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			for _, name := range []string{"dimensions", "empty_init", "bounds_once", "alignment", "control", "library"} {
				t.Run(name, func(t *testing.T) {
					for _, n := range []uintptr{1, 4, 17} {
						if name == "control" && n < 5 {
							continue
						}
						assertProgramResult(t, p, name, 1, n)
					}
				})
			}
		})
	}
}

func TestAutomaticVLALifetime(t *testing.T) {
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
	provider, err := CompileProgramWithSymbols([]TranslationUnit{{Source: `
int posix_memalign(void **, unsigned long, unsigned long);
void free(void *);
static int allocations, releases, rejected;
int tracked_alloc(void **out, unsigned long align, unsigned long bytes) {
    int result = posix_memalign(out, align, bytes);
    if (!result) ++allocations;
    return result;
}
void tracked_free(void *p) { if (p) { ++releases; *(int *)p = 0; } free(p); }
int outstanding(void) { return allocations - releases; }
int allocated(void) { return allocations; }
void tracked_abort(void) { ++rejected; }
int rejected_count(void) { return rejected; }
`}}, compile.TargetSpec{}, abi.C, NativeSymbols{Functions: functions})
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Close()
	for _, hook := range []struct{ key, name string }{
		{"c:vla:posix_memalign", "tracked_alloc"}, {"c:vla:free", "tracked_free"},
		{"c:vla:abort", "tracked_abort"},
	} {
		addr, err := provider.native.codes[provider.exports[hook.name]].EntryAddress()
		if err != nil {
			t.Fatal(err)
		}
		functions[hook.key] = addr
	}
	const source = `
#include <setjmp.h>
struct Pair { int left, right; };
static struct Pair make_pair(int n) {
    struct Pair a[n]; a[0].left = 19; a[0].right = 23;
    return a[0];
}
int aggregate_return(int n) { struct Pair p = make_pair(n); return p.left + p.right == 42; }
static jmp_buf env;
static int visits;
int longjmp_reenter(int n) {
    visits = 0;
    if (setjmp(env) != 0) ++visits;
    { int a[n]; a[0] = visits; if (a[0] < 3) longjmp(env, 1); }
    return visits == 3;
}
int fallthrough(int n) { { int a[n]; a[0] = 1; } return 1; }
int early_return(int n) { int a[n]; a[0] = 1; return a[0]; }
int excessive_size(unsigned long n) { int a[n]; return 1; }
int negative_bound(long n) { int a[n]; return 1; }
int loop_exit(int n) {
    int sum = 0;
    for (int i = 0; i < 5; ++i) {
        int a[n]; a[0] = i;
        if (i == 1) continue;
        if (i == 4) break;
        sum += a[0];
    }
    return sum == 5;
}
int backward(int n) {
    int i = 0;
again:
    { int a[n]; a[0] = ++i; if (a[0] < 4) goto again; }
    return i == 4;
}
`
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, tc.abi, NativeSymbols{Functions: functions})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			for _, name := range []string{"fallthrough", "early_return", "loop_exit", "backward", "aggregate_return", "longjmp_reenter"} {
				t.Run(name, func(t *testing.T) {
					before, err := provider.Call("allocated")
					if err != nil {
						t.Fatal(err)
					}
					// 7 ints would sit in the frame buffer (256 bytes), not the allocator.
					assertProgramResult(t, p, name, 1, 300)
					after, err := provider.Call("allocated")
					if err != nil {
						t.Fatal(err)
					}
					if after <= before {
						t.Fatal("VLA allocation hook was not called")
					}
					assertProgramResult(t, provider, "outstanding", 0)
				})
			}
			t.Run("invalid_sizes", func(t *testing.T) {
				before, err := provider.Call("allocated")
				if err != nil {
					t.Fatal(err)
				}
				rejected, err := provider.Call("rejected_count")
				if err != nil {
					t.Fatal(err)
				}
				assertProgramResult(t, p, "excessive_size", 1, (^uintptr(0)>>2 + 1))
				assertProgramResult(t, p, "negative_bound", 1, ^uintptr(0))
				assertProgramResult(t, p, "negative_bound", 1, 0)
				assertProgramResult(t, provider, "allocated", int32(before))
				assertProgramResult(t, provider, "rejected_count", int32(rejected)+3)
			})
		})
	}
}
