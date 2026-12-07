//go:build linux

package main

import (
	"bytes"
	"debug/elf"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// Interposition of libc's longjmp family in hosted executables and objects
// (docs/DESIGN-unwind.md 2.3): a gcc-built native helper calls longjmp,
// _longjmp and siglongjmp (and __longjmp_chk, which glibc's fortified headers
// call instead) with nyancc buffers and with its own, over nyancc frames.

const interposeNative = `#include <setjmp.h>
#include <signal.h>

/* A native frame with its own buffer: calls f with it; returns the value
   delivered by the jump (plus 100 for sigsetjmp, so the paths differ). */
int native_run(void (*f)(void *, int), int how) {
    jmp_buf b;
    sigjmp_buf sb;
    if (how == 2) {
        int r = sigsetjmp(sb, 1);
        if (r == 0)
            f(sb, how);
        return r + 100;
    }
    int r = how == 1 ? _setjmp(b) : setjmp(b);
    if (r == 0)
        f(b, how);
    return r;
}

void native_jump(void *buf, int how, int v) {
    if (how == 0) longjmp(buf, v);
    if (how == 1) _longjmp(buf, v);
    siglongjmp(buf, v);
}
`

const interposeProgram = `#include <stdio.h>
#include <stdlib.h>
#include <setjmp.h>
#include <signal.h>
#include <stdunwind.h>
unwind_tag(int) E;
int native_run(void (*)(void *, int), int);
[[nyancc::async_signal_safe]] void native_jump(void *, int, int);
static jmp_buf jb;
static void *nbuf;
static sigjmp_buf sjb;
static void note(int *p) { printf("[c%d]", *p); }

static void cb_plain(void *b, int how) { native_jump(b, how, 7); }
static void cb_scope(void *b, int how) { [[nyancc::cleanup(note)]] int a = 1; native_jump(b, how, 7); }
static void cb_defer(void *b, int how) { [[nyancc::defer]] printf("[d]"); native_jump(b, how, 7); }
static void cb_try(void *b, int how) { try { native_jump(b, how, 7); } catch (&E, int v) { printf("no\n"); } }
static void cb_deep(void *b, int how) { [[nyancc::cleanup(note)]] int a = 1; [[nyancc::cleanup(note)]] int c = 2; [[nyancc::defer]] printf("[d]"); native_jump(b, how, 7); }
static void handler(int s) { native_jump(sjb, 2, 4); }
static void handler2(int s) { native_jump(nbuf, 2, 4); }
static void cb_signal(void *b, int how) { nbuf = b; signal(SIGUSR2, handler2); (raise)(SIGUSR2); }

/* Every scope and every raise still works after a jump that was allowed. */
static int healthy(void) {
    { [[nyancc::cleanup(note)]] int a = 5; }
    try { raise(&E, 3); } catch (&E, int v) { return v; }
    return -1;
}

static void nyancc_scope(int how) { [[nyancc::cleanup(note)]] int a = 2; native_jump(how == 2 ? (void *)sjb : (void *)jb, how, 9); }
static void nyancc_defer(int how) { [[nyancc::defer]] printf("[d]"); native_jump(how == 2 ? (void *)sjb : (void *)jb, how, 9); }
static void nyancc_try(int how) { try { native_jump(how == 2 ? (void *)sjb : (void *)jb, how, 9); } catch (&E, int v) { printf("no\n"); } }
static void nyancc_plain(int how) { native_jump(how == 2 ? (void *)sjb : (void *)jb, how, 9); }
static int outer(int how) {
    [[nyancc::cleanup(note)]] int o = 8;
    int r = native_run(cb_plain, how);
    return r + healthy();
}

int main(int argc, char **argv) {
    int mode = argc > 1 ? atoi(argv[1]) : 0;
    int how = argc > 2 ? atoi(argv[2]) : 0;
    switch (mode) {
    case 0: printf("run %d health %d\n", native_run(cb_plain, how), healthy()); return 0;
    case 1: printf("outer %d\n", outer(how)); return 0;
    case 2: native_run(cb_scope, how); return 0;
    case 3: native_run(cb_defer, how); return 0;
    case 4: native_run(cb_try, how); return 0;
    case 5: native_run(cb_deep, how); return 0;
    case 10: { int r; if (how == 2) r = sigsetjmp(sjb, 1); else r = setjmp(jb); if (r == 0) nyancc_plain(how); printf("nyancc %d health %d\n", r, healthy()); return 0; }
    case 11: { int r; if (how == 2) r = sigsetjmp(sjb, 1); else r = setjmp(jb); if (r == 0) nyancc_scope(how); return 0; }
    case 12: { int r; if (how == 2) r = sigsetjmp(sjb, 1); else r = setjmp(jb); if (r == 0) nyancc_defer(how); return 0; }
    case 13: { int r; if (how == 2) r = sigsetjmp(sjb, 1); else r = setjmp(jb); if (r == 0) nyancc_try(how); return 0; }
    case 20: signal(SIGUSR1, handler); { int r = sigsetjmp(sjb, 1); if (r == 0) (raise)(SIGUSR1); printf("handler %d\n", r); } return 0;
    case 21: native_run(cb_signal, 2); return 0;
    }
    return 1;
}
`

type interposeBuild struct {
	name string
	// native is the gcc flags of the helper; fortified helpers call
	// __longjmp_chk.
	native []string
	// forms of the link: "-o", "emit-object"
	link string
}

type interposeCase struct {
	args   []string
	stdout string // exact stdout on success
	bail   string // substring of stderr; the program must die from SIGABRT
}

func interposeCases() []interposeCase {
	var cases []interposeCase
	for how := 0; how < 3; how++ {
		h := fmt.Sprint(how)
		resumed := map[int]string{0: "7", 1: "7", 2: "107"}[how]
		// A native jump over nyancc frames that hold no scope is forwarded to
		// libc, and the chain is whole afterwards.
		cases = append(cases,
			interposeCase{args: []string{"0", h}, stdout: "[c5]run " + resumed + " health 3\n"},
			interposeCase{args: []string{"1", h}, stdout: "[c5][c8]outer " + map[int]string{0: "10", 1: "10", 2: "110"}[how] + "\n"},
		)
		// ...but not over a scope, a defer or a try: the message names them.
		// A bail takes about a second here (the kernel's abort handling), so
		// the other jump functions are tried with the scope case only.
		cases = append(cases,
			interposeCase{args: []string{"2", h}, bail: "would skip 1 clean-up scope: 'cb_scope'"},
			interposeCase{args: []string{"11", h}, bail: "nyancc: unwind: longjmp would skip 1 clean-up scope: 'nyancc_scope'"},
			interposeCase{args: []string{"10", h}, stdout: "[c5]nyancc 9 health 3\n"},
		)
		if how != 0 {
			continue
		}
		cases = append(cases,
			interposeCase{args: []string{"3", h}, bail: "would skip 1 clean-up scope: 'cb_defer'"},
			interposeCase{args: []string{"4", h}, bail: "would skip 1 clean-up scope: 'cb_try'"},
			interposeCase{args: []string{"5", h}, bail: "would skip 1 clean-up scope: 'cb_deep'"},
			interposeCase{args: []string{"12", h}, bail: "nyancc: unwind: longjmp would skip 1 clean-up scope: 'nyancc_defer'"},
			interposeCase{args: []string{"13", h}, bail: "nyancc: unwind: longjmp would skip 1 clean-up scope: 'nyancc_try'"},
		)
	}
	return append(cases,
		interposeCase{args: []string{"20"}, stdout: "handler 4\n"},
		interposeCase{args: []string{"21"}, bail: "called in a signal handler that nyancc entered"})
}

func (b interposeBuild) run(t *testing.T) {
	t.Parallel()
	driver := setjmpTestDriver(t)
	dir := t.TempDir()
	native := writeExecutableTestSource(t, dir, "native.c", interposeNative)
	nativeObject := filepath.Join(dir, "native.o")
	args := append(append([]string{"-c"}, b.native...), native, "-o", nativeObject)
	if out, err := exec.Command(driver, args...).CombinedOutput(); err != nil {
		t.Fatalf("gcc %v: %v\n%s", args, err, out)
	}
	if f, err := elf.Open(nativeObject); err != nil {
		t.Fatal(err)
	} else {
		symbols, _ := f.Symbols()
		f.Close()
		chk := false
		for _, s := range symbols {
			chk = chk || s.Name == "__longjmp_chk" && s.Section == elf.SHN_UNDEF
		}
		if chk != slices.Contains(b.native, "-D_FORTIFY_SOURCE=2") {
			t.Fatalf("the helper calls __longjmp_chk: %v, flags %v", chk, b.native)
		}
	}
	source := writeExecutableTestSource(t, dir, "program.c", interposeProgram)
	output := filepath.Join(dir, "program")
	switch b.link {
	case "-o":
		var stdout, stderr bytes.Buffer
		if status := run([]string{"-o", output, "-cc", driver, "-L" + dir, "-l:native.o", source}, &stdout, &stderr); status != 0 {
			t.Fatalf("compile returned %d, stderr %q", status, &stderr)
		}
	case "emit-object":
		var object, stderr bytes.Buffer
		if status := run([]string{"-emit-object", source}, &object, &stderr); status != 0 {
			t.Fatalf("emit returned %d, stderr %q", status, &stderr)
		}
		objectPath := filepath.Join(dir, "program.o")
		if err := os.WriteFile(objectPath, object.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(driver, objectPath, nativeObject, "-o", output, "-pthread").CombinedOutput(); err != nil {
			t.Fatalf("link: %v\n%s", err, out)
		}
	}
	for _, c := range interposeCases() {
		t.Run(strings.Join(c.args, "-"), func(t *testing.T) {
			t.Parallel()
			if c.bail != "" {
				stderr, sig := runQuietBailing(t, output, c.args...)
				if sig.String() != "aborted" || !strings.Contains(stderr, c.bail) {
					t.Errorf("signal %v, stderr %q, want it to contain %q", sig, stderr, c.bail)
				}
				return
			}
			got, err := exec.Command(output, c.args...).CombinedOutput()
			if err != nil || string(got) != c.stdout {
				t.Errorf("%v, output %q, want %q", err, got, c.stdout)
			}
		})
	}
}

func TestExecutableInterposedLongjmp(t *testing.T) {
	for _, b := range []interposeBuild{
		{"-o", []string{"-O0"}, "-o"},
		{"-o fortified", []string{"-O2", "-D_FORTIFY_SOURCE=2"}, "-o"},
		{"emit-object", []string{"-O0"}, "emit-object"},
		{"emit-object fortified", []string{"-O2", "-D_FORTIFY_SOURCE=2"}, "emit-object"},
	} {
		t.Run(b.name, b.run)
	}
}

// runQuietBailing is runBailing without the core dump of every abort.
func runQuietBailing(t *testing.T, path string, args ...string) (string, syscall.Signal) {
	t.Helper()
	return runBailing(t, "/bin/sh", append([]string{"-c", "ulimit -c 0; exec \"$0\" \"$@\"", path}, args...)...)
}

// A shared library that calls longjmp through the PLT reaches the executable's
// definition, whether it was linked in or opened with dlopen.
func TestExecutableInterposedLongjmpSharedLibrary(t *testing.T) {
	driver := setjmpTestDriver(t)
	dir := t.TempDir()
	lib := writeExecutableTestSource(t, dir, "h.c", `#include <setjmp.h>
void h_longjmp(jmp_buf b, int v) { longjmp(b, v); }
int h_run(void (*f)(void *)) { jmp_buf b; int r = setjmp(b); if (r == 0) f(b); return r; }
`)
	for _, fortify := range []bool{false, true} {
		flags := []string{"-shared", "-fPIC", "-O0"}
		if fortify {
			flags = []string{"-shared", "-fPIC", "-O2", "-D_FORTIFY_SOURCE=2"}
		}
		so := filepath.Join(dir, fmt.Sprintf("libh%v.so", fortify))
		if out, err := exec.Command(driver, append(flags, lib, "-o", so)...).CombinedOutput(); err != nil {
			t.Fatalf("gcc: %v\n%s", err, out)
		}
		t.Run(fmt.Sprintf("fortify=%v", fortify), func(t *testing.T) {
			t.Parallel()
			program := fmt.Sprintf(`#include <stdio.h>
#include <setjmp.h>
#include <stdunwind.h>
unwind_tag(int) E;
void h_longjmp(jmp_buf, int);
int h_run(void (*)(void *));
void *dlopen(const char *, int);
void *dlsym(void *, const char *);
static jmp_buf jb;
static void note(int *p) { printf("[c%%d]", *p); }
static void scope(void) { [[nyancc::cleanup(note)]] int a = 2; h_longjmp(jb, 5); }
static void leave(void *b) { ((void (*)(void *, int))h_longjmp)(b, 4); }
static void leave_scope(void *b) { [[nyancc::cleanup(note)]] int a = 3; ((void (*)(void *, int))h_longjmp)(b, 4); }
int main(int argc, char **argv) {
    int mode = argc > 1 ? argv[1][0] - '0' : 0;
    int r;
    switch (mode) {
    case 0: r = setjmp(jb); if (r == 0) h_longjmp(jb, 6); printf("r=%%d\n", r); return 0;
    case 1: r = setjmp(jb); if (r == 0) scope(); return 0;
    case 2: printf("run=%%d\n", h_run(leave)); return 0;
    case 3: printf("run=%%d\n", h_run(leave_scope)); return 0;
    case 4: {
        void *lib = dlopen("%s", 2);
        void (*jump)(jmp_buf, int) = (void (*)(jmp_buf, int))dlsym(lib, "h_longjmp");
        r = setjmp(jb); if (r == 0) jump(jb, 8); printf("dlopen r=%%d\n", r); return 0;
    }
    }
    return 1;
}
`, so)
			source := writeExecutableTestSource(t, dir, fmt.Sprintf("hp%v.c", fortify), program)
			output := filepath.Join(dir, fmt.Sprintf("hp%v", fortify))
			var stdout, stderr bytes.Buffer
			link := "-l:" + filepath.Base(so)
			if status := run([]string{"-o", output, "-cc", driver, "-L" + dir, link, source}, &stdout, &stderr); status != 0 {
				t.Fatalf("compile returned %d, stderr %q", status, &stderr)
			}
			env := append(os.Environ(), "LD_LIBRARY_PATH="+dir)
			for _, c := range []struct{ mode, out string }{{"0", "r=6\n"}, {"2", "run=4\n"}, {"4", "dlopen r=8\n"}} {
				cmd := exec.Command(output, c.mode)
				cmd.Env = env
				if got, err := cmd.CombinedOutput(); err != nil || string(got) != c.out {
					t.Errorf("mode %s: %v, output %q, want %q", c.mode, err, got, c.out)
				}
			}
			for _, c := range []struct{ mode, bail string }{
				{"1", "nyancc: unwind: longjmp would skip 1 clean-up scope: 'scope'"},
				{"3", "would skip 1 clean-up scope: 'leave_scope'"},
			} {
				cmd := exec.Command("/bin/sh", "-c", "ulimit -c 0; exec \"$0\" \"$@\"", output, c.mode)
				cmd.Env = env
				var errBuf bytes.Buffer
				cmd.Stderr = &errBuf
				err := cmd.Run()
				if err == nil || !strings.Contains(errBuf.String(), c.bail) {
					t.Errorf("mode %s: %v, stderr %q, want %q", c.mode, err, errBuf.String(), c.bail)
				}
			}
		})
	}
}

func objectSymbols(t *testing.T, object []byte) map[string]elf.Symbol {
	t.Helper()
	f, err := elf.NewFile(bytes.NewReader(object))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	symbols, err := f.Symbols()
	if err != nil {
		t.Fatal(err)
	}
	result := make(map[string]elf.Symbol)
	for _, s := range symbols {
		result[s.Name] = s
	}
	return result
}

// What an object defines: the four names, weak and visible, when the unit uses
// the unwind chain or setjmp; nothing when it does neither; never when the
// unit defines the name itself. Needs no linker, so it runs for both targets.
func TestObjectInterposedLongjmpSymbols(t *testing.T) {
	skipOnILP32Host(t)
	dir := t.TempDir()
	emit := func(t *testing.T, target, body string) map[string]elf.Symbol {
		t.Helper()
		source := writeExecutableTestSource(t, dir, "o.c", body)
		var object, stderr bytes.Buffer
		if status := run([]string{"-emit-object", "-target", target, source}, &object, &stderr); status != 0 {
			t.Fatalf("emit returned %d, stderr %q", status, &stderr)
		}
		return objectSymbols(t, object.Bytes())
	}
	names := []string{"longjmp", "_longjmp", "siglongjmp", "__longjmp_chk"}
	for _, target := range []string{"amd64", "arm64"} {
		t.Run(target, func(t *testing.T) {
			for _, c := range []struct{ name, body string }{
				{"setjmp", "#include <setjmp.h>\njmp_buf jb;\nint f(void) { int r = setjmp(jb); return r; }\n"},
				{"scope", "#include <stdunwind.h>\nstatic void n(int *p) {}\nvoid g(void);\nvoid f(void) { [[nyancc::cleanup(n)]] int a = 1; g(); }\n"},
			} {
				symbols := emit(t, target, c.body)
				for _, name := range names {
					s, ok := symbols[name]
					if !ok || s.Section == elf.SHN_UNDEF || elf.ST_BIND(s.Info) != elf.STB_WEAK || elf.ST_VISIBILITY(s.Other) != elf.STV_DEFAULT || elf.ST_TYPE(s.Info) != elf.STT_FUNC {
						t.Errorf("%s: %s = %+v (present %v), want a weak default-visibility function", c.name, name, s, ok)
					}
				}
				for _, name := range []string{"dlsym", "getauxval"} {
					if s, ok := symbols[name]; !ok || s.Section != elf.SHN_UNDEF || elf.ST_BIND(s.Info) != elf.STB_WEAK {
						t.Errorf("%s: %s should be a weak undefined reference (the object must link with no libc), got %+v (present %v)", c.name, name, s, ok)
					}
				}
			}
			symbols := emit(t, target, "int f(int x) { return x + 1; }\n")
			for _, name := range append(names, "dlsym") {
				if _, ok := symbols[name]; ok {
					t.Errorf("a unit without setjmp or scopes mentions %s", name)
				}
			}
			// The unit's own longjmp is the one the object defines.
			symbols = emit(t, target, "#include <setjmp.h>\n#include <stdunwind.h>\nstatic void n(int *p) {}\nvoid g(void);\n[[noreturn]] void longjmp(jmp_buf b, int v) { for (;;) ; }\nvoid f(void) { [[nyancc::cleanup(n)]] int a = 1; g(); }\n")
			if s := symbols["longjmp"]; elf.ST_BIND(s.Info) != elf.STB_GLOBAL || s.Section == elf.SHN_UNDEF {
				t.Errorf("own longjmp: %+v, want a global definition", s)
			}
			if s := symbols["_longjmp"]; elf.ST_BIND(s.Info) != elf.STB_WEAK {
				t.Errorf("own longjmp: _longjmp %+v, want the weak alias", s)
			}
		})
	}
}

// Two nyancc objects linked together, and a nyancc object with a C object that
// defines longjmp itself: the weak definitions never collide. The C object's
// own definition wins for native callers.
func TestObjectInterposedLongjmpLinking(t *testing.T) {
	driver := setjmpTestDriver(t)
	dir := t.TempDir()
	emit := func(name, body string) string {
		source := writeExecutableTestSource(t, dir, name+".c", body)
		var object, stderr bytes.Buffer
		if status := run([]string{"-emit-object", source}, &object, &stderr); status != 0 {
			t.Fatalf("emit %s returned %d, stderr %q", name, status, &stderr)
		}
		path := filepath.Join(dir, name+".o")
		if err := os.WriteFile(path, object.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	first := emit("first", `#include <stdio.h>
#include <setjmp.h>
jmp_buf jb;
void second(void);
void native_jump(void);
int main(int argc, char **argv) {
    int r = setjmp(jb);
    if (r == 0) { if (argc > 1) native_jump(); else second(); }
    printf("r=%d\n", r);
    return 0;
}
`)
	second := emit("second", `#include <setjmp.h>
#include <stdunwind.h>
extern jmp_buf jb;
static void note(int *p) {}
void second(void) { jmp_buf mine; if (setjmp(mine) == 0) longjmp(mine, 1); longjmp(jb, 6); }
void other(void) { [[nyancc::cleanup(note)]] int a = 1; }
`)
	native := writeExecutableTestSource(t, dir, "native.c", "#include <setjmp.h>\nextern jmp_buf jb;\nvoid native_jump(void) { longjmp(jb, 3); }\n")
	nativeObject := filepath.Join(dir, "native.o")
	if out, err := exec.Command(driver, "-c", native, "-o", nativeObject).CombinedOutput(); err != nil {
		t.Fatalf("gcc: %v\n%s", err, out)
	}
	link := func(t *testing.T, objects ...string) string {
		output := filepath.Join(dir, "linked")
		if out, err := exec.Command(driver, append(objects, "-o", output, "-pthread")...).CombinedOutput(); err != nil {
			t.Fatalf("link: %v\n%s", err, out)
		}
		return output
	}
	t.Run("two-nyancc-objects", func(t *testing.T) {
		output := link(t, first, second, nativeObject)
		if got, err := exec.Command(output).CombinedOutput(); err != nil || string(got) != "r=6\n" {
			t.Errorf("run: %v %q", err, got)
		}
		if got, err := exec.Command(output, "x").CombinedOutput(); err != nil || string(got) != "r=3\n" {
			t.Errorf("native jump: %v %q", err, got)
		}
		f, err := elf.Open(output)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		dynamic, _ := f.DynamicSymbols()
		found := false
		for _, s := range dynamic {
			found = found || s.Name == "longjmp" && s.Section != elf.SHN_UNDEF
		}
		if !found {
			t.Error("the executable does not export longjmp (libc's would be used by shared libraries)")
		}
	})
	t.Run("user-definition-wins", func(t *testing.T) {
		user := writeExecutableTestSource(t, dir, "user.c", "long write(int, const void *, unsigned long);\nvoid _exit(int);\nvoid longjmp(void *b, int v) { write(1, \"user longjmp\\n\", 13); _exit(3); }\nvoid native_jump(void) { longjmp(0, 3); }\n")
		userObject := filepath.Join(dir, "user.o")
		if out, err := exec.Command(driver, "-c", "-fno-builtin", user, "-o", userObject).CombinedOutput(); err != nil {
			t.Fatalf("gcc: %v\n%s", err, out)
		}
		output := link(t, first, second, userObject)
		// nyancc's own longjmp calls are not affected by the user's definition.
		if got, err := exec.Command(output).CombinedOutput(); err != nil || string(got) != "r=6\n" {
			t.Errorf("nyancc call: %v %q", err, got)
		}
		got, err := exec.Command(output, "x").CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 3 || string(got) != "user longjmp\n" {
			t.Errorf("native call: %v %q", err, got)
		}
	})
	t.Run("static", func(t *testing.T) {
		// Archive members of a static libc define the same names (weakly):
		// no duplicate definition. A native buffer has no libc function to
		// be forwarded to with dlsym, so it stops the program.
		output := filepath.Join(dir, "static")
		if out, err := exec.Command(driver, first, second, nativeObject, "-static", "-o", output, "-pthread").CombinedOutput(); err != nil {
			t.Skipf("no static libc: %v\n%s", err, out)
		}
		if got, err := exec.Command(output).CombinedOutput(); err != nil || string(got) != "r=6\n" {
			t.Errorf("run: %v %q", err, got)
		}
		if got, err := exec.Command(output, "x").CombinedOutput(); err != nil || string(got) != "r=3\n" {
			t.Errorf("native jump to a nyancc buffer: %v %q", err, got)
		}
	})
}

// A freestanding executable has no libc: the interposing functions and the
// calls to dlsym are absent, and a buffer not made by nyancc stops the program.
func TestExecutableInterposedLongjmpFreestanding(t *testing.T) {
	driver := freestandingTestCompiler(t)
	dir := t.TempDir()
	source := writeExecutableTestSource(t, dir, "free.c", `#include <setjmp.h>
#include <stdunwind.h>
static jmp_buf jb, fake;
static void note(int *p) {}
int _start(void) {
    [[nyancc::cleanup(note)]] int a = 1;
    int r = setjmp(jb);
    if (r == 0) longjmp(jb, 7);
    for (int i = 0; i < 64; i++)
        ((unsigned long long *)fake)[i % 8] = 0x1234;
    longjmp(fake, 1);
}
`)
	image := filepath.Join(dir, "free")
	var stdout, stderr bytes.Buffer
	if status := run([]string{"-ffreestanding", "-nostdlib", "-o", image, "-cc", driver, source}, &stdout, &stderr); status != 0 {
		t.Fatalf("compile returned %d, stderr %q", status, &stderr)
	}
	f, err := elf.Open(image)
	if err != nil {
		t.Fatal(err)
	}
	symbols, _ := f.Symbols()
	f.Close()
	for _, s := range symbols {
		if s.Name == "longjmp" || s.Name == "__longjmp_chk" || s.Name == "dlsym" || strings.Contains(s.Name, "__nyancc_x_") {
			t.Errorf("freestanding executable has symbol %s", s.Name)
		}
	}
	message, aborted := runFreestandingBail(t, image)
	if !aborted || !strings.Contains(message, "jmp_buf not created by nyancc's setjmp") {
		t.Errorf("aborted %v, stderr %q", aborted, message)
	}
}

// In a static link there is no next definition for dlsym(RTLD_NEXT) to find:
// a jump with a native buffer cannot be forwarded and stops the program, with
// the message about dlsym or, when a record is live and the archive did not
// supply getauxval (weakly referenced, so not pulled in), the one about
// getauxval (a nyancc buffer is still checked and resumed).
func TestObjectInterposedLongjmpStatic(t *testing.T) {
	driver := setjmpTestDriver(t)
	dir := t.TempDir()
	native := writeExecutableTestSource(t, dir, "native.c", interposeNative)
	source := writeExecutableTestSource(t, dir, "program.c", interposeProgram)
	var object, stderr bytes.Buffer
	if status := run([]string{"-emit-object", source}, &object, &stderr); status != 0 {
		t.Fatalf("emit returned %d, stderr %q", status, &stderr)
	}
	objectPath := filepath.Join(dir, "program.o")
	if err := os.WriteFile(objectPath, object.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "static")
	if out, err := exec.Command(driver, objectPath, native, "-static", "-o", output, "-pthread").CombinedOutput(); err != nil {
		t.Skipf("no static libc: %v\n%s", err, out)
	}
	if got, err := exec.Command(output, "10", "0").CombinedOutput(); err != nil || string(got) != "[c5]nyancc 9 health 3\n" {
		t.Errorf("nyancc buffer: %v %q", err, got)
	}
	stderrText, sig := runQuietBailing(t, output, "11", "0")
	if sig.String() != "aborted" || !strings.Contains(stderrText, "nyancc: unwind: longjmp would skip 1 clean-up scope: 'nyancc_scope'") {
		t.Errorf("nyancc buffer over a scope: %v %q", sig, stderrText)
	}
	stderrText, sig = runQuietBailing(t, output, "0", "0")
	if sig.String() != "aborted" || !strings.Contains(stderrText, "cannot be found with dlsym(RTLD_NEXT)") && !strings.Contains(stderrText, "getauxval is not linked") {
		t.Errorf("native buffer: %v %q", sig, stderrText)
	}
}
