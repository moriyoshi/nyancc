//go:build linux

package nyancc

import (
	"strings"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestAllocaBasics(t *testing.T) {
	requireJITHost(t)
	libc, err := purego.Dlopen("libc.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Skipf("GNU libc unavailable: %v", err)
	}
	defer purego.Dlclose(libc)
	symbols := NativeSymbols{Functions: make(map[string]uintptr)}
	for _, name := range []string{"posix_memalign", "free", "memset", "abort"} {
		addr, err := purego.Dlsym(libc, name)
		if err != nil {
			t.Fatal(err)
		}
		symbols.Functions[name] = addr
	}
	const source = `
#include <alloca.h>
#include <stddef.h>
void *memset(void *, int, unsigned long);
int sum(int n) {
    int *a = alloca(n * sizeof(int));
    for (int i = 0; i < n; ++i) a[i] = i;
    int s = 0;
    for (int i = 0; i < n; ++i) s += a[i];
    return s;
}
int builtin_spellings(int n) {
    char *a = __builtin_alloca(n);
    char *b = __nyancc_alloca(n);
    memset(a, 1, n); memset(b, 2, n);
    return a != b && a[n-1] == 1 && b[n-1] == 2;
}
int aligned(int n) {
    char *a = __builtin_alloca_with_align(n, 256);
    char *b = __builtin_alloca_with_align_and_max(n, 512, 4096);
    char *c = __builtin_alloca(n);
    a[n-1] = 1; b[n-1] = 2; c[n-1] = 3;
    return ((unsigned long)a & 31) == 0 && ((unsigned long)b & 63) == 0 &&
        ((unsigned long)c & 15) == 0 && a[n-1] + b[n-1] + c[n-1] == 6;
}
int zero_size(int n) {
    void *a = alloca(0), *b = alloca(0);
    return a && b && a != b && ((unsigned long)a & 15) == 0;
}
int once(int n) {
    int x = 0;
    char *a = alloca((++x, n));
    a[n-1] = 5;
    return x == 1 && a[n-1] == 5;
}
static int recursive(int n) {
    if (!n) return 0;
    int *a = alloca(sizeof(int) * 4);
    a[3] = n;
    int t = recursive(n - 1);
    return a[3] + t;
}
int recursion(int n) { return recursive(n) == n * (n + 1) / 2; }
int control(int n) {
    int sum = 0;
    for (int i = 0; i < n; ++i) {
        int *a = alloca(64);
        a[0] = i;
        if (i == 1) continue;
        if (i == 4) break;
        sum += a[0];
    }
    int i = 0;
again:
    { int *b = alloca(32); b[0] = ++i; sum += b[0];
      if (i < 3) goto again; }
    return sum == 11;
}
int statement_expression(int n) {
    char *p = ({ char *q = alloca(n); q[0] = 9; q; });
    return p[0] == 9;
}
int chain(int n) {
    /* blocks live until the function returns: all earlier ones stay valid */
    long *a[8];
    for (int i = 0; i < 8; ++i) { a[i] = alloca(24); a[i][0] = i; a[i][2] = i * 3; }
    long s = 0;
    for (int i = 0; i < 8; ++i) s += a[i][0] + a[i][2];
    return s == 28 + 84;
}
int sized_expression(int n) {
    return sizeof(alloca(n)) == sizeof(void *) && sizeof(__builtin_alloca(n)) == sizeof(void *);
}
`
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders(), GNU: true}}}, compile.TargetSpec{}, tc.abi, symbols)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "sum", 45, 10)
			for _, name := range []string{"builtin_spellings", "aligned", "once", "recursion", "control", "statement_expression", "chain", "sized_expression"} {
				t.Run(name, func(t *testing.T) {
					for _, n := range []uintptr{8, 17} {
						if name == "control" && n < 5 {
							continue
						}
						assertProgramResult(t, p, name, 1, n)
					}
				})
			}
			assertProgramResult(t, p, "zero_size", 1, 0)
		})
	}
}

func TestAllocaStrictRejection(t *testing.T) {
	requireJITHost(t)
	for _, tc := range []struct {
		name, source, want string
		options            SourceOptions
	}{
		{"strict-builtin", "void *f(unsigned long n) { return __builtin_alloca(n); }", "__builtin_alloca", SourceOptions{}},
		{"strict-alloca-undeclared", "void *f(unsigned long n) { return alloca(n); }", "alloca", SourceOptions{}},
		{"strict-header-no-macro", "#include <alloca.h>\nvoid *f(unsigned long n) { return alloca(n); }", "", SourceOptions{IncludeFS: StandardHeaders()}},
		{"address-of", "void *alloca(unsigned long);\nvoid *(*f(void))(unsigned long) { return alloca; }", "alloca is a built-in; its address cannot be taken", SourceOptions{GNU: true}},
		{"address-of-builtin", "void *(*f(void))(unsigned long) { return __builtin_alloca; }", "its address cannot be taken", SourceOptions{GNU: true}},
		{"bad-alignment", "void *f(unsigned long n) { return __builtin_alloca_with_align(n, 24); }", "alignment must be a power of two", SourceOptions{GNU: true}},
		{"non-constant-alignment", "void *f(unsigned long n) { return __builtin_alloca_with_align(n, n); }", "integer constant expression", SourceOptions{GNU: true}},
		{"file-scope", "void *p = __nyancc_alloca(4);", "inside a function body", SourceOptions{}},
		{"non-integer-size", "void *f(void *q) { return __nyancc_alloca(q); }", "requires an integer", SourceOptions{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CompileProgramWithSymbols([]TranslationUnit{{Source: tc.source, Options: tc.options}}, compile.TargetSpec{}, abi.C, NativeSymbols{})
			if tc.want == "" {
				// the declaration alone compiles; the call has no definition
				if err == nil || !strings.Contains(err.Error(), "alloca") {
					t.Fatalf("got %v, want an unresolved alloca", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error containing %q", err, tc.want)
			}
		})
	}
	// Strict C23 keeps alloca an ordinary identifier: the program's own works.
	p, err := CompileProgramWithSymbols([]TranslationUnit{{Source: "int alloca(int n) { return n + 1; }\nint f(int n) { return alloca(n); }"}}, compile.TargetSpec{}, abi.C, NativeSymbols{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	assertProgramResult(t, p, "f", 8, 7)
}

func TestAllocaLifetime(t *testing.T) {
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
	// The provider counts allocations and releases, and poisons the first
	// user word of a freed block (the block base + 16 for the default
	// alignment), so a read after the release shows.
	provider, err := CompileProgramWithSymbols([]TranslationUnit{{Source: `
int posix_memalign(void **, unsigned long, unsigned long);
void free(void *);
static int allocations, releases, rejected;
int tracked_alloc(void **out, unsigned long align, unsigned long bytes) {
    int result = posix_memalign(out, align, bytes);
    if (!result) ++allocations;
    return result;
}
void tracked_free(void *p) { if (p) { ++releases; if (releases > 0) *(long *)((char *)p + 16) = -1; } free(p); }
int outstanding(void) { return allocations - releases; }
int allocated(void) { return allocations; }
int released(void) { return releases; }
void tracked_abort(void) { ++rejected; }
int rejected_count(void) { return rejected; }
`}}, compile.TargetSpec{}, abi.C, NativeSymbols{Functions: functions})
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Close()
	for _, hook := range []struct{ key, name string }{
		{"c:vla:posix_memalign", "tracked_alloc"}, {"c:vla:free", "tracked_free"},
		{"c:vla:abort", "tracked_abort"}, {"released", "released"},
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
int released(void);
void *memset(void *, int, unsigned long);
unwind_tag(int) E;
static int trace_released[8], traced;
static void seen(long **p) {
    /* the cleanup still reads alloca memory and sees the blocks alive */
    trace_released[traced++] = released();
    trace_released[traced++] = (int)(*p)[0];
}
int early_return(int n) { char *a = alloca(n); a[0] = 1; return a[0]; }
int fallthrough(int n) { char *a = alloca(n); a[0] = 1; (void)a; return 1; }
int many(int n) {
    int s = 0;
    for (int i = 0; i < 100; ++i) { char *a = alloca(n); a[0] = 1; s += a[0]; }
    return s == 100;
}
int loop_exit(int n) {
    int sum = 0;
    for (int i = 0; i < 5; ++i) {
        char *a = alloca(n); a[0] = i;
        if (i == 1) continue;
        if (i == 4) break;
        sum += a[0];
    }
    return sum == 5;
}
static int recursive(int n) {
    if (!n) return 0;
    long *a = alloca(24 + 600); a[0] = n;
    return recursive(n - 1) + (int)a[0];
}
int recursion(int n) { return recursive(n) == n * (n + 1) / 2; }
int with_cleanup(int n) {
    traced = 0;
    long *a = alloca(n * sizeof(long));
    a[0] = 77;
    [[nyancc::cleanup(seen)]] long *b = a;
    long *c = alloca(n * sizeof(long));
    c[0] = 5;
    return (int)(a[0] + c[0]) == 82;
}
int ordering_observed(int n) {
    /* with_cleanup ran: the release counter seen by the cleanup is the
       number before the function's own blocks were freed */
    return traced == 2 && trace_released[1] == 77;
}
int with_defer(int n) {
    long *a = alloca(n * sizeof(long));
    a[0] = 41;
    long seen_value = 0;
    { [[nyancc::defer]] seen_value = a[0]; }
    return seen_value == 41;
}
static void thrower(int n) {
    long *a = alloca(n * sizeof(long));
    a[0] = n;
    long *b = alloca(32);
    b[0] = 1;
    if (n > 0) raise(&E, (int)a[0]);
}
int raising(int n) {
    int caught = 0;
    try { thrower(n); } catch (&E, int v) { caught = v; }
    return caught == n;
}
static void shallow(int n) {
    char *a = alloca(n); a[0] = 1;
    thrower(n);
}
int raise_through(int n) {
    int caught = 0;
    try { shallow(n); } catch (&E, int v) { caught = v; }
    return caught == n;
}
int try_in_alloca_frame(int n) {
    long *a = alloca(n * sizeof(long));
    a[0] = 6;
    int caught = 0;
    try { thrower(n); } catch (&E, int v) { caught = v; }
    return caught == n && a[0] == 6;
}
static jmp_buf env;
static int visits;
int longjmp_reenter(int n) {
    visits = 0;
    if (setjmp(env) != 0) ++visits;
    { long *a = alloca(n * sizeof(long)); a[0] = visits; if (a[0] < 3) longjmp(env, 1); }
    return visits == 3;
}
static void leaker(int n) { char *a = alloca(n); a[0] = 1; longjmp(env, 1); }
int longjmp_leak(int n) {
    int r = setjmp(env);
    if (r == 0) { leaker(n); return 0; }
    return 1;
}
int oversized(unsigned long n) { char *a = alloca(n); (void)a; return 1; }
int wrapping(void) { char *a = alloca(~0ul - 3); (void)a; return 1; }
int side_effect_size(int n) { int i = 0; char *a = alloca(n + i++); a[0] = 1; return i == 1; }
`
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			unit := TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders(), GNU: true, Hosted: true}}
			p, err := CompileProgramWithSymbols([]TranslationUnit{unit}, compile.TargetSpec{}, tc.abi, NativeSymbols{Functions: functions})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			for _, name := range []string{"early_return", "fallthrough", "many", "loop_exit", "recursion", "with_cleanup", "with_defer", "raising", "raise_through", "try_in_alloca_frame", "longjmp_reenter", "side_effect_size"} {
				t.Run(name, func(t *testing.T) {
					before, err := provider.Call("allocated")
					if err != nil {
						t.Fatal(err)
					}
					held, _ := provider.Call("outstanding")
					// Sizes above the frame arena (512 bytes) take the allocator.
					arg := uintptr(700)
					if name == "recursion" {
						arg = 7
					}
					assertProgramResult(t, p, name, 1, arg)
					after, err := provider.Call("allocated")
					if err != nil {
						t.Fatal(err)
					}
					if after <= before {
						t.Fatal("the allocation hook was not called")
					}
					// Every block of the call is released; only the leak of an
					// earlier longjmp (below) may be outstanding.
					assertProgramResult(t, provider, "outstanding", int32(held))
				})
			}
			t.Run("cleanup_runs_before_release", func(t *testing.T) {
				assertProgramResult(t, p, "with_cleanup", 1, 3)
				assertProgramResult(t, p, "ordering_observed", 1, 0)
			})
			t.Run("longjmp_leak", func(t *testing.T) {
				before, _ := provider.Call("outstanding")
				assertProgramResult(t, p, "longjmp_leak", 1, 900)
				after, _ := provider.Call("outstanding")
				if int32(after) != int32(before)+1 {
					t.Fatalf("outstanding %d -> %d, want one leaked block", int32(before), int32(after))
				}
			})
			t.Run("unwind_longjmp", func(t *testing.T) {
				// With -funwind-longjmp the skipped frame's blocks are freed.
				unit := unit
				unit.Options.UnwindLongjmp = true
				q, err := CompileProgramWithSymbols([]TranslationUnit{unit}, compile.TargetSpec{}, tc.abi, NativeSymbols{Functions: functions})
				if err != nil {
					t.Fatal(err)
				}
				defer q.Close()
				before, _ := provider.Call("outstanding")
				assertProgramResult(t, q, "longjmp_leak", 1, 900)
				after, _ := provider.Call("outstanding")
				if after != before {
					t.Fatalf("outstanding %d -> %d, want no leak", int32(before), int32(after))
				}
			})
			t.Run("invalid_sizes", func(t *testing.T) {
				rejected, _ := provider.Call("rejected_count")
				allocated, _ := provider.Call("allocated")
				assertProgramResult(t, p, "oversized", 1, (^uintptr(0)>>2 + 1))
				assertProgramResult(t, p, "wrapping", 1)
				assertProgramResult(t, p, "oversized", 1, ^uintptr(0))
				assertProgramResult(t, provider, "rejected_count", int32(rejected)+3)
				assertProgramResult(t, provider, "allocated", int32(allocated))
			})
		})
	}
}
