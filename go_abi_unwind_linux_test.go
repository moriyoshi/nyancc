//go:build linux && (amd64 || arm64 || 386)

package nyancc

// A go_abi function has no unwind records of its own (try, raise and clean-ups
// are refused in it), but it calls nyancc C functions that may use them. A C
// function the go_abi body calls is entered from the cross-call bridge, not
// from nyancc code, so it registers a boundary: a try inside it works, and a raise
// that leaves it stops the program with the boundary message instead of
// unwinding across Go frames. Each program runs in a child test process because
// a failed guard ends it.

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func TestGoABIUnwindChild(t *testing.T) {
	path := os.Getenv("NYANCC_GOABI_UNWIND")
	if path == "" {
		t.Skip("child helper")
	}
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	program, err := CompileProgramWithSymbols([]TranslationUnit{{Source: string(src), Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, abiC(), NativeSymbols{})
	if err != nil {
		os.Stderr.WriteString("COMPILE ERROR: " + err.Error() + "\n")
		os.Exit(250)
	}
	got, err := program.Call("entry", 3)
	if err != nil {
		os.Stderr.WriteString("CALL ERROR: " + err.Error() + "\n")
		os.Exit(251)
	}
	os.Stdout.WriteString("result " + string(rune('0'+got)) + "\n")
	os.Exit(0)
}

func runGoABIUnwind(t *testing.T, source string) (stdout, stderr string, code int) {
	t.Helper()
	requireJITHost(t)
	path := filepath.Join(t.TempDir(), "p.c")
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestGoABIUnwindChild$")
	cmd.Env = append(os.Environ(), "NYANCC_GOABI_UNWIND="+path)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return out.String(), errb.String(), code
}

func TestGoABIOverUnwindingCallees(t *testing.T) {
	skipOnILP32Host(t)
	if !frontend.GoABISplit {
		t.Skip("try and raise need Go's split prologue (go1.27)")
	}
	t.Run("try inside the callee", func(t *testing.T) {
		out, errText, code := runGoABIUnwind(t, unwindPrelude+`
static int inner(int n) { try { if (n == 3) raise(&E, 4); return n; } catch (&E, int e) { return e + 1; } }
[[nyancc::go_abi]] int entry(int n) { return inner(n) + inner(n - 1) - 5; }
`)
		if code != 0 || out != "result 2\n" {
			t.Fatalf("status %d, stdout %q, stderr %q", code, out, errText)
		}
	})
	t.Run("raise from the callee with no handler in the Go-ABI frames", func(t *testing.T) {
		_, errText, code := runGoABIUnwind(t, unwindPrelude+`
static void raiser(int n) { raise(&E, n); }
[[nyancc::go_abi]] int entry(int n) { raiser(n); return 0; }
`)
		if code == 0 || !strings.Contains(errText, "raise of &E: no handler") {
			t.Fatalf("status %d, stderr %q: want the program stopped", code, errText)
		}
	})
	t.Run("a call that passes a frame address is not gated: its raise stops at the boundary", func(t *testing.T) {
		_, errText, code := runGoABIUnwind(t, unwindPrelude+`
static void raiser(int *p) { raise(&E, *p); }
[[nyancc::go_abi]] int entry(int n) { int v = n; try { raiser(&v); } catch (&E, int e) { return e; } return 0; }
`)
		if code == 0 || !strings.Contains(errText, "reached a boundary") {
			t.Fatalf("status %d, stderr %q: want a boundary stop", code, errText)
		}
	})
}

// A raise that cannot be caught stops the program where it was raised, before
// any clean-up runs, as in C-ABI functions; every other guard of the status
// form is a message too.
func TestGoABIRaiseFailStop(t *testing.T) {
	skipOnILP32Host(t)
	if !frontend.GoABISplit {
		t.Skip("needs Go's split prologue (go1.27)")
	}
	for _, tc := range []struct{ name, source, want string }{
		{"no handler", unwindPrelude + `
[[nyancc::go_abi]] int entry(int n) { [[nyancc::cleanup(note)]] int a = 1; raise(&E, n); return 0; }`, "raise of &E: no handler in this thread's chain (no clean-up has run)"},
		{"unmatched tag", unwindPrelude + `
[[nyancc::go_abi]] void raiser(int n) { raise(&L, n); }
[[nyancc::go_abi]] int entry(int n) { try { raiser(n); } catch (&E, int e) { return e; } return 0; }`, "raise of &L: no handler"},
		{"raise in its own handler", unwindPrelude + `
[[nyancc::go_abi]] int entry(int n) { try { raise(&E, 1); } catch (&E, int e) { raise(&E, 2); } return 0; }`, "raise of &E: no handler"},
		{"raise in a clean-up during an unwind", unwindPrelude + `
static void bad(int *p);
[[nyancc::go_abi]] void thrower(int n) { raise(&E, n); }
[[nyancc::go_abi]] void cleanup_raises(int *p) { raise(&L, 5); }
[[nyancc::go_abi]] int entry(int n) {
  try { [[nyancc::defer]] thrower(1); thrower(n); } catch (&E, int e) { return e; }
  return 0;
}`, "double fault"},
		{"too many active try statements", unwindPrelude + `
[[nyancc::go_abi]] int nest(int d) { try { if (d == 0) return 0; return nest(d - 1); } catch (...) { return -1; } }
[[nyancc::go_abi]] int entry(int n) { return nest(40); }`, "more than 32 try statements"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, errText, code := runGoABIUnwind(t, tc.source)
			if code == 0 || !strings.Contains(errText, tc.want) {
				t.Fatalf("status %d, stdout %q, stderr %q: want the program stopped with %q", code, out, errText, tc.want)
			}
		})
	}
}
