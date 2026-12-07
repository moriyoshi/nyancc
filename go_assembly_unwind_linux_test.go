//go:build linux && (amd64 || arm64)

package nyancc

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/moriyoshi/nyanjit/compile"
)

// Go assembly built from C functions that raise and catch: the C bodies run
// on the system stack through the native-call bindings, so the checkpoints' frames
// stay live. The chain head is per thread, in thread-local storage the generated
// package provides; goroutines on different threads keep separate chains.
func TestEmitGoAssemblyUnwind(t *testing.T) {
	const source = `
#include <stdunwind.h>
unwind_tag(int) E;
static _Thread_local int trace;
static void note(int *p) { trace += *p; }
static void deep(int n) { [[nyancc::cleanup(note)]] int a = 1; if (n == 0) raise(&E, 7); deep(n - 1); }
extern "Go" int Caught(int n) {
    trace = 0;
    int r = 0;
    try { deep(n); r = -1; } catch (&E, int v) { r = v; }
    return r * 1000 + trace;
}
extern "Go" int Plain(int n) { [[nyancc::cleanup(note)]] int a = n; return n + 1; }
`
	const caller = `package main
import (
    "runtime"
    "sync"
)
func main() {
    var workers sync.WaitGroup
    for i := 0; i < 4; i++ {
        workers.Go(func() {
            for j := 0; j < 200; j++ {
                n := int32(j % 9)
                if Caught(n) != 7000 + n + 1 || Plain(3) != 4 { panic("unwind result") }
                runtime.Gosched()
            }
        })
    }
    runtime.GC()
    workers.Wait()
}
`
	buildAndRunGoAssemblyUnwind(t, source, caller, false)
}

func buildAndRunGoAssemblyUnwind(t *testing.T, source, caller string, hosted bool) {
	t.Helper()
	buildAndRunGoAssemblyUnwindOptions(t, source, caller, SourceOptions{Hosted: hosted, IncludeFS: StandardHeaders()})
}

func buildAndRunGoAssemblyUnwindOptions(t *testing.T, source, caller string, options SourceOptions) {
	t.Helper()
	sums, err := os.ReadFile("go.sum")
	if err != nil {
		t.Fatal(err)
	}
	spec := compile.TargetSpec{Architecture: runtime.GOARCH}
	decl, asm, err := EmitGoAssemblyPackageUnits([]TranslationUnit{{Source: source, Options: options}}, spec, "main", nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, text := range map[string]string{
		"go.mod": "module fixture\n\ngo 1.26.0\n\nrequire github.com/ebitengine/purego v0.12.0-alpha.2\n",
		"go.sum": string(sums), "caller.go": caller, "entries.go": decl, "entries.s": asm,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	tool := filepath.Join(runtime.GOROOT(), "bin", "go")
	env := append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
	build := exec.Command(tool, "build", "-mod=mod", ".")
	build.Dir, build.Env = dir, env
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, output)
	}
	if output, err := exec.Command(filepath.Join(dir, "fixture")).CombinedOutput(); err != nil {
		t.Fatalf("run fixture: %v\n%s", err, output)
	}
}

// Go assembly has no code ranges (docs/DESIGN-unwind.md, "Boundaries"), so a
// callback that the bundled qsort called would be a boundary: Go assembly
// keeps the C library's qsort, bsearch and call_once for a unit that includes
// <stdunwind.h>, and they work as the C library's do.
func TestEmitGoAssemblyUnwindKeepsLibcQsort(t *testing.T) {
	const source = `
#include <stdlib.h>
#include <threads.h>
#include <stdunwind.h>
unwind_tag(int) E;
static int cmp(const void *a, const void *b) { int x = *(const int *)a, y = *(const int *)b; return (x > y) - (x < y); }
static void once_body(void) {}
extern "Go" int Sorted(int n) {
    int v[300];
    for (int i = 0; i < 300; i++) v[i] = (i * 7919 + n) % 300;
    qsort(v, 300, sizeof v[0], cmp);
    for (int i = 0; i < 300; i++) if (v[i] != i) return -1;
    int k = 77;
    if (!bsearch(&k, v, 300, sizeof v[0], cmp)) return -2;
    once_flag f = ONCE_FLAG_INIT;
    call_once(&f, once_body);
    int r = 0;
    try { raise(&E, 5); } catch (&E, int e) { r = e; }
    return r;
}
`
	const caller = `package main
import "runtime"
func main() {
    for i := 0; i < 50; i++ {
        if r := Sorted(int32(i)); r != 5 { panic(r) }
        runtime.Gosched()
    }
}
`
	buildAndRunGoAssemblyUnwind(t, source, caller, true)
}

// -funwind-longjmp in Go assembly: a longjmp over clean-up scopes runs them.
func TestEmitGoAssemblyUnwindLongjmp(t *testing.T) {
	const source = `
#include <setjmp.h>
#include <stdunwind.h>
static _Thread_local int trace;
static void note(int *p) { trace = trace * 10 + *p; }
static void deep(jmp_buf b, int n) { [[nyancc::cleanup(note)]] int a = n; if (n == 1) longjmp(b, 5); deep(b, n - 1); }
extern "Go" int Jumped(int n) {
    trace = 0;
    jmp_buf b;
    int r = setjmp(b);
    if (r == 0) deep(b, n);
    return r * 100000 + trace;
}
`
	const caller = `package main
func main() {
    if Jumped(3) != 500123 { panic("longjmp over scopes") }
}
`
	buildAndRunGoAssemblyUnwindOptions(t, source, caller, SourceOptions{IncludeFS: StandardHeaders(), UnwindLongjmp: true})
}
