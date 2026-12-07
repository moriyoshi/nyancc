//go:build linux && (amd64 || arm64)

package nyancc

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestEmitObjectUnitsCLinkage(t *testing.T) {
	const first = `
static long add(long n) { return n + 10; }
extern long shared, peer(long), foreign(long);
long entry(long n) { return foreign(add(n)) + peer(n) + shared; }
`
	const second = `
static long add(long n) { return n + 20; }
long shared = 2;
long peer(long n) { return add(n); }
`
	code, err := EmitObjectUnits([]TranslationUnit{{Source: first}, {Source: second}}, compile.TargetSpec{}, abi.C)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "combined.o")
	if err := os.WriteFile(path, code, 0600); err != nil {
		t.Fatal(err)
	}
	external := filepath.Join(dir, "external.c")
	if err := os.WriteFile(external, []byte("long foreign(long n) { return n + 4; }\n"), 0600); err != nil {
		t.Fatal(err)
	}
	module := loadObjectFixture(t, dir, path, external)
	var entry func(int64) int64
	purego.RegisterLibFunc(&entry, module, "entry")
	if got := entry(3); got != 42 {
		t.Fatalf("entry(3) returned %d, want 42", got)
	}
}

func TestEmitObjectOpaqueAggregateInterop(t *testing.T) {
	const types = `
union wide { unsigned char bytes[24]; double alignment; };
union floats { double first, second; };
struct flags { signed int a:13; unsigned int b:19; signed int c:17; };
`
	const source = types + `
extern union wide native_edit(long, long, long, long, long, long, long, long,
                            struct flags, union wide, union floats);
union wide transfer(struct flags s, union wide w, union floats f) {
    s.a -= 3;
    return native_edit(1, 2, 3, 4, 5, 6, 7, 8, s, w, f);
}
union floats increment(union floats f) {
    f.first += 1.25;
    return f;
}
`
	const outside = types + `
extern union wide transfer(struct flags, union wide, union floats);
extern union floats increment(union floats);
union wide native_edit(long a, long b, long c, long d, long e, long f, long g, long h,
                       struct flags s, union wide w, union floats data) {
    if (a != 1 || b != 2 || c != 3 || d != 4 || e != 5 || f != 6 || g != 7 || h != 8 ||
        s.a != -1237 || s.b != 500001 || s.c != -59531 || data.second != 6.5) {
        w.bytes[0] = 0;
        return w;
    }
    for (int i = 0; i < 24; i++) w.bytes[i] += i;
    return w;
}
int native_check(void) {
    struct flags s = { -1234, 500001, -59531 };
    union floats f = { .first = 6.5 };
    union wide w;
    for (int i = 0; i < 24; i++) w.bytes[i] = i + 1;
    if (increment(f).second != 7.75) return 1;
    w = transfer(s, w, f);
    for (int i = 0; i < 24; i++) if (w.bytes[i] != 2*i + 1) return 2;
    return 0;
}
`
	dir := t.TempDir()
	object := writeObjectFixture(t, dir, "opaque.o", source, abi.C)
	caller := filepath.Join(dir, "caller.c")
	if err := os.WriteFile(caller, []byte(outside), 0600); err != nil {
		t.Fatal(err)
	}
	module := loadObjectFixture(t, dir, object, caller)
	var check func() int32
	purego.RegisterLibFunc(&check, module, "native_check")
	if result := check(); result != 0 {
		t.Fatalf("C ABI interoperation returned %d", result)
	}
}

func TestEmitObjectThreadLocalSharedLibrary(t *testing.T) {
	dir := t.TempDir()
	const source = `
extern thread_local long external_tls;
thread_local long seed = 5;
static thread_local long visits;
static long shared_value = 20;
static thread_local long *shared = &shared_value;
long step(void) {
  static thread_local long nested = 2;
  return seed++ + visits++ + external_tls++ + nested++ + *shared;
}
long *current_seed(void) { return &seed; }
`
	object := writeObjectFixture(t, dir, "tls.o", source, abi.C)
	native := filepath.Join(dir, "native.c")
	if err := os.WriteFile(native, []byte("_Thread_local long external_tls = 15;\n"), 0600); err != nil {
		t.Fatal(err)
	}
	module := loadObjectFixture(t, dir, object, native)
	var step func() int64
	var seed func() uintptr
	purego.RegisterLibFunc(&step, module, "step")
	purego.RegisterLibFunc(&seed, module, "current_seed")

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	first, second := step(), step()
	if first != 42 || second != 46 {
		t.Fatalf("original thread got %d, %d", first, second)
	}
	type threadResult struct {
		first, second int64
		address       uintptr
	}
	results := make(chan threadResult)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		results <- threadResult{step(), step(), seed()}
	}()
	other := <-results
	if other.first != 42 || other.second != 46 || other.address == seed() {
		t.Fatalf("separate thread returned %+v, original TLS address %#x", other, seed())
	}
	if third := step(); third != 50 {
		t.Fatalf("original thread got %d after calls on both threads", third)
	}
}

func TestEmitObjectNativeRuntime(t *testing.T) {
	dir := t.TempDir()
	const source = `
#include <setjmp.h>
#include <stdatomic.h>
static void escape(jmp_buf env) { longjmp(env, 7); }
int jump_back(void) {
  jmp_buf env;
  volatile int value = 3;
  if (setjmp(env) == 0) {
    value = 42;
    escape(env);
  }
  atomic_signal_fence(memory_order_seq_cst);
  return value;
}
int use_vla(int n) {
  int a[n] = {};
  a[n - 1] = 42;
  return a[0] + a[n - 1];
}
`
	object := writeObjectFixture(t, dir, "runtime.o", source, abi.C)
	module := loadObjectFixture(t, dir, object)
	var jump func() int32
	var useVLA func(int32) int32
	purego.RegisterLibFunc(&jump, module, "jump_back")
	purego.RegisterLibFunc(&useVLA, module, "use_vla")
	if got := jump(); got != 42 {
		t.Fatalf("setjmp and longjmp returned %d", got)
	}
	for _, n := range []int32{2, 117, 2500} {
		if got := useVLA(n); got != 42 {
			t.Fatalf("use_vla(%d) returned %d", n, got)
		}
	}
}

func TestEmitObjectC23Library(t *testing.T) {
	dir := t.TempDir()
	const firstSource = `
#include <stdbit.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <uchar.h>
#include <wchar.h>
typedef long (*conversion)(const char *, char **, int);
extern conversion from_peer(void);
int use_library(void) {
  char text[16];
  char *end;
  unsigned value;
  if (strtol("0b101010!", &end, 0) != 42 || *end != '!') return 1;
  if (from_peer() != strtol) return 2;
  if (sscanf("101010", "%b", &value) != 1 || value != 42) return 3;
  if (swscanf(L"101010", L"%b", &value) != 1 || value != 42) return 4;
  if (snprintf(text, sizeof text, "%w32d", 42) != 2 || strcmp(text, "42")) return 5;
  memset_explicit(text, 'x', 2);
  if (strcmp(text, "xx") || stdc_count_ones(42UL) != 3) return 6;
  mbstate_t state = {};
  char8_t character;
  if (mbrtoc8(&character, "A", 1, &state) != 1 || character != 'A') return 7;
  return 0;
}
`
	const secondSource = `
#include <stdlib.h>
typedef long (*conversion)(const char *, char **, int);
conversion from_peer(void) { return strtol; }
`
	first := writeObjectFixture(t, dir, "first.o", firstSource, abi.C)
	second := writeObjectFixture(t, dir, "second.o", secondSource, abi.C)
	module := loadObjectFixture(t, dir, first, second)
	var check func() int32
	purego.RegisterLibFunc(&check, module, "use_library")
	if got := check(); got != 0 {
		t.Fatalf("C23 library check returned %d", got)
	}
}

func loadObjectFixture(t *testing.T, dir string, sources ...string) uintptr {
	t.Helper()
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("C compiler unavailable")
	}
	path := filepath.Join(dir, "fixture.so")
	args := append([]string{"-shared", "-fPIC", "-Wl,-z,text", "-o", path}, sources...)
	if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
		t.Fatalf("link shared fixture: %v\n%s", err, out)
	}
	module, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := purego.Dlclose(module); err != nil {
			t.Error(err)
		}
	})
	return module
}
