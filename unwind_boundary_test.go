//go:build linux && (amd64 || arm64 || 386)

package nyancc

// The precise boundary rule (docs/DESIGN-unwind.md, "Boundaries"): a function
// that can be entered from outside the chain reads its return address, and a
// nyancc caller makes it an ordinary frame. These tests cover the JIT: callers
// that are nyancc code (through pointers), native callers (qsort, a thread, a
// signal handler), the host gateway, a second Program, and a spoofed or
// meaningless return address. The linked-executable cases are in
// cmd/nyancc/unwind_executable_linux_test.go.

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

var unwindBoundaryCases = []unwindCase{
	{name: "nyancc-pointer-chain-passes-through-several-levels", source: unwindPrelude + `
static void leaf(void) { [[nyancc::cleanup(note)]] int a = 3; raise(&E, 9); }
static void mid(void (*f)(void)) { [[nyancc::cleanup(note)]] int a = 2; f(); }
static void (*table[2])(void (*)(void)) = { mid, mid };
int main(void) {
    try { [[nyancc::cleanup(note)]] int a = 1; table[1](leaf); } catch (&E, int e) { printf(" caught %d\n", e); }
    return 0;
}`, want: "[c3][c2][c1] caught 9\n"},

	// A function with no scope of its own and no raise in sight registers
	// nothing when a nyancc function called it (and the pop must notice).
	{name: "plain-callbacks-push-nothing-for-a-nyancc-caller", source: unwindPrelude + `
static int count;
static void plain(void) { count++; }
static void relay(void (*f)(void)) { f(); }
int main(void) {
    for (int i = 0; i < 1000; i++) relay(plain);
    try { relay(plain); raise(&E, count); } catch (&E, int e) { printf("%d\n", e); }
    return 0;
}`, want: "1001\n"},

	{name: "handler-beyond-a-pointer-call-sees-the-record-of-a-callback-with-scopes", source: unwindPrelude + `
static void inner(void) { [[nyancc::cleanup(note)]] int a = 2; raise(&E, 4); }
static void cb(void) { [[nyancc::cleanup(note)]] int a = 1; inner(); }
int main(void) {
    void (*f)(void) = cb;
    int n = 0;
    try { f(); } catch (&E, int e) { n = e; }
    try { f(); } catch (&E, int e) { n += e; }
    printf(" %d\n", n);
    return 0;
}`, want: "[c2][c1][c2][c1] 8\n"},

	// A raise in a handler with no try at all is a compile-time error now
	// (docs/DESIGN-unwind.md 2.4, signal_safety_test.go). With a try inside the
	// handler that does not match, the compiler cannot prove it and the
	// boundary record of the handler (entered through the entry thunk of
	// library/signal.c, so from a gateway) stops the program at run time.
	{name: "signal-handler-is-a-boundary", source: unwindPrelude + `
#include <signal.h>
static void handler(int s) { try { raise(&E, s); } catch (&L, long e) { } }
int main(void) {
    signal(SIGTERM, handler);
    try { (raise)(SIGTERM); } catch (&E, int e) { printf("caught\n"); }
    return 0;
}`, bail: "reached a boundary: 'handler' was entered from a gateway"},

	{name: "signal-handler-with-its-own-try-is-fine", source: unwindPrelude + `
#include <signal.h>
long write(int, const void *, unsigned long);
static void handler(int s) { try { raise(&E, s); } catch (&E, int e) { write(1, e == SIGTERM ? "in handler 1\n" : "in handler 0\n", 13); } }
int main(void) {
    signal(SIGTERM, handler);
    (raise)(SIGTERM);
    return 0;
}`, want: "in handler 1\n"},

	// Entries behind an adapter (variadic and record signatures, large
	// frames) cannot see their real caller: the return address is the
	// adapter's, so the rule stays conservative there.
	{name: "variadic-callback-through-pointer-stays-conservative", source: unwindPrelude + `
#include <stdarg.h>
static void vcb(int n, ...) { raise(&E, n); }
int main(void) {
    void (*f)(int, ...) = vcb;
    try { f(1, 2); } catch (&E, int e) { printf("caught\n"); }
    return 0;
}`, bail: "reached a boundary: 'vcb' was entered from native code"},

	// The bundled exit code is nyancc-generated but not part of the chain: its
	// callers are gateways.
	{name: "atexit-handler-called-by-bundled-library-is-a-gateway-boundary", source: unwindPrelude + `
static void handler(void) { raise(&E, 1); }
int main(void) {
    atexit(handler);
    return 0;
}`, bail: "reached a boundary: 'handler' was entered from a gateway"},

	// A spoofed or meaningless return address is never taken for nyancc: the
	// hook classifies the way a function prologue does.
	{name: "caller-kind-of-meaningless-addresses", source: unwindPrelude + `
static int global;
static void f(void) { [[nyancc::cleanup(note)]] int a = 1; raise(&E, 1); }
int main(void) {
    void (*p)(void) = f;
    int local;
    printf("%lu %lu %lu %lu\n", __nyancc_unwind_caller_kind(0), __nyancc_unwind_caller_kind((unsigned long)&local),
        __nyancc_unwind_caller_kind((unsigned long)&global), __nyancc_unwind_caller_kind((unsigned long)printf));
    printf("%lu %lu\n", __nyancc_unwind_caller_kind(~0UL & ~15UL), __nyancc_unwind_caller_kind(16));
    printf("%lu\n", __nyancc_unwind_caller_kind((unsigned long)p + 8));
    return 0;
}`, want: "3 1 1 1\n1 1\n0\n"},
}

func TestUnwindBoundary(t *testing.T) {
	skipOnILP32Host(t)
	for _, fl := range unwindFlavors {
		t.Run(fl.name, func(t *testing.T) {
			for _, tc := range unwindBoundaryCases {
				t.Run(tc.name, func(t *testing.T) { checkUnwindCase(t, tc, fl.flavor) })
			}
		})
	}
}

// TestUnwindBoundaryChild runs the host-side scenarios: the program is
// entered by Program.Call (the gateway) instead of RunMain, or two Programs
// of one process call each other.
func TestUnwindBoundaryChild(t *testing.T) {
	scenario := os.Getenv("NYANCC_BOUNDARY_SCENARIO")
	if scenario == "" {
		t.Skip("child helper")
	}
	flavor := abi.C
	if os.Getenv("NYANCC_UNWIND_ABI") == "go" {
		flavor = abi.Go
	}
	compileUnit := func(path string) *Program {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		p, err := CompileProgram([]TranslationUnit{{Source: string(src), Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, flavor)
		if err != nil {
			fmt.Fprintf(os.Stderr, "COMPILE ERROR: %v\n", err)
			os.Exit(250)
		}
		return p
	}
	dir := os.Getenv("NYANCC_UNWIND_MAIN")
	switch scenario {
	case "call":
		p := compileUnit(filepath.Join(dir, "a.c"))
		r, err := p.Call(os.Getenv("NYANCC_BOUNDARY_ENTRY"))
		fmt.Printf("returned %d %v\n", r, err)
	case "corrupt":
		// The registry is wrong before first use: nothing may be taken for
		// nyancc, so the call through a pointer is a boundary.
		a := compileUnit(filepath.Join(dir, "a.c"))
		a.ranges.header[2] ^= 1
		r, err := a.Call("a_pass")
		fmt.Printf("a_pass %d %v\n", r, err)
	case "plain":
		a, b := compileUnit(filepath.Join(dir, "a.c")), compileUnit(filepath.Join(dir, "b.c"))
		plain, err := a.CEntryAddress("a_plain")
		if err != nil {
			t.Fatal(err)
		}
		bcall, err := b.CEntryAddress("b_call2")
		if err != nil {
			t.Fatal(err)
		}
		r, err := a.Call("a_run", bcall, plain)
		fmt.Printf("run %d %v\n", r, err)
	case "two":
		a, b := compileUnit(filepath.Join(dir, "a.c")), compileUnit(filepath.Join(dir, "b.c"))
		r, err := a.Call("a_pass")
		fmt.Printf("a_pass %d %v\n", r, err)
		cb, err := a.CEntryAddress("a_cb")
		if err != nil {
			t.Fatal(err)
		}
		if os.Getenv("NYANCC_BOUNDARY_ENTRY") == "reverse" {
		} else if os.Getenv("NYANCC_BOUNDARY_ENTRY") == "reverse" {
			// b calls a's callback, and a's callback calls back into b.
			bcb, err := b.CEntryAddress("b_cb")
			if err != nil {
				t.Fatal(err)
			}
			r, err = a.Call("a_call", bcb)
		} else {
			r, err = b.Call("b_call", cb)
		}
		fmt.Printf("cross %d %v\n", r, err)
	}
	os.Exit(0)
}

func runBoundaryChild(t *testing.T, scenario string, files map[string]string, flavor abi.Flavor, entry string) unwindResult {
	t.Helper()
	requireJITHost(t)
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestUnwindBoundaryChild$")
	cmd.Env = append(os.Environ(), "NYANCC_BOUNDARY_SCENARIO="+scenario, "NYANCC_UNWIND_MAIN="+dir, "NYANCC_BOUNDARY_ENTRY="+entry)
	if flavor == abi.Go {
		cmd.Env = append(cmd.Env, "NYANCC_UNWIND_ABI=go")
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	code := 0
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			t.Fatal(err)
		}
	}
	return unwindResult{out.String(), errb.String(), code}
}

// A host call enters through the gateway: the function is a boundary, whose
// caller kind is native (the Code.Call gateway is nyanjit's, outside every
// range nyancc knows; nyancc's Go entry adapter tail-calls the body, so the return
// address is the same).
func TestUnwindBoundaryHostCall(t *testing.T) {
	const entrySource = unwindPrelude + `
static void inner(void) { [[nyancc::cleanup(note)]] int a = 1; raise(&E, 1); }
int entry(void) { inner(); return 0; }
int entry_try(void) { try { inner(); } catch (&E, int e) { return 5 + e; } return 0; }
`
	for _, fl := range unwindFlavors {
		t.Run(fl.name, func(t *testing.T) {
			r := runBoundaryChild(t, "call", map[string]string{"a.c": entrySource}, fl.flavor, "entry")
			want := "'entry' was entered from native code"
			if r.code == 0 || !strings.Contains(r.stderr, "reached a boundary: "+want) || strings.Contains(r.stdout, "[c1]") {
				t.Errorf("%s: status %d stdout %q stderr %q", fl.name, r.code, r.stdout, r.stderr)
			}
			r = runBoundaryChild(t, "call", map[string]string{"a.c": entrySource}, fl.flavor, "entry_try")
			if r.code != 0 || r.stdout != "returned 6 <nil>\n" {
				t.Errorf("%s: a try inside the entered function: status %d stdout %q stderr %q", fl.name, r.code, r.stdout, r.stderr)
			}
		})
	}
}

// Two Programs of one process have two copies of the unwind library, so two
// chains: code of the other Program is not nyancc code to this chain, and a
// function the other Program calls through a pointer is a boundary.
func TestUnwindBoundaryTwoPrograms(t *testing.T) {
	const a = unwindPrelude + `
void a_cb(void) { [[nyancc::cleanup(note)]] int x = 7; raise(&E, 1); }
int a_pass(void) { void (*f)(void) = a_cb; try { f(); } catch (&E, int e) { return 11; } return 0; }
void a_call(void (*f)(void)) { try { f(); } catch (&E, int e) { printf("a caught\n"); } }
`
	const b = `
void b_call(void (*f)(void)) { f(); }
void b_cb(void);
void b_cb(void) { }
`
	for _, fl := range unwindFlavors {
		t.Run(fl.name, func(t *testing.T) {
			r := runBoundaryChild(t, "two", map[string]string{"a.c": a, "b.c": b}, fl.flavor, "")
			if r.code == 0 || !strings.HasPrefix(r.stdout, "a_pass 11 <nil>\n") ||
				!strings.Contains(r.stderr, "reached a boundary: 'a_cb' was entered from native code") || strings.Contains(r.stdout, "cross") {
				t.Errorf("status %d stdout %q stderr %q", r.code, r.stdout, r.stderr)
			}
		})
	}
}

// An exported function whose address nyancc code never takes is still entered
// from outside the chain whenever the host or another Program takes its
// address (Program.CEntryAddress) or calls it by name (Program.Call): the API
// exposes every external definition, so every one is a candidate in the JIT.
// Here b calls a's a_plain below a try of a; if a_plain were not a candidate
// the raise would skip b's frame and be caught silently.
func TestUnwindBoundaryExportedFromOtherProgram(t *testing.T) {
	const a = unwindPrelude + `
void a_plain(void) { raise(&E, 1); }
void a_run(void (*f)(void (*)(void)), void (*g)(void)) { try { f(g); } catch (&E, int e) { printf("a caught\n"); } }
`
	const b = `
void b_call2(void (*f)(void)) { f(); }
`
	for _, fl := range unwindFlavors {
		t.Run(fl.name, func(t *testing.T) {
			r := runBoundaryChild(t, "plain", map[string]string{"a.c": a, "b.c": b}, fl.flavor, "")
			if r.code == 0 || strings.Contains(r.stdout, "a caught") ||
				!strings.Contains(r.stderr, "reached a boundary: 'a_plain' was entered from native code") {
				t.Errorf("status %d stdout %q stderr %q", r.code, r.stdout, r.stderr)
			}
		})
	}
}

// A direct call of an exported function by nyancc code is not a boundary, and a
// raise passes through it (it has no scope, so it registers nothing).
func TestUnwindBoundaryExportedDirectCall(t *testing.T) {
	for _, fl := range unwindFlavors {
		t.Run(fl.name, func(t *testing.T) {
			checkUnwindCase(t, unwindCase{name: "exported-direct", source: unwindPrelude + `
void exported_plain(void) { raise(&E, 5); }
void exported_scoped(void) { [[nyancc::cleanup(note)]] int a = 2; exported_plain(); }
int main(void) {
    try { exported_scoped(); } catch (&E, int e) { printf(" caught %d\n", e); }
    return 0;
}`, want: "[c2] caught 5\n"}, fl.flavor)
		})
	}
}

// A wrong code-range table is never read as nyancc: the checks fail, every
// return address is of an unknown caller, and the entries are boundaries.
func TestUnwindBoundaryCorruptRegistry(t *testing.T) {
	const a = unwindPrelude + `
void a_cb(void) { raise(&E, 1); }
int a_pass(void) { void (*f)(void) = a_cb; try { f(); } catch (&E, int e) { return 11; } return 0; }
`
	for _, fl := range unwindFlavors {
		t.Run(fl.name, func(t *testing.T) {
			r := runBoundaryChild(t, "corrupt", map[string]string{"a.c": a}, fl.flavor, "")
			if r.code == 0 || !strings.Contains(r.stderr, "reached a boundary: 'a_cb' was entered from an unknown caller") {
				t.Errorf("status %d stdout %q stderr %q", r.code, r.stdout, r.stderr)
			}
		})
	}
}
