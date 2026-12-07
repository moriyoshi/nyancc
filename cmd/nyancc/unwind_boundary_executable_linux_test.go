//go:build linux

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The precise boundary rule in linked output (docs/DESIGN-unwind.md,
// "Boundaries"): the program's function bodies are in the section nyancc_text,
// the linker bounds it for the whole link (every object of an executable or
// shared object), and a function that can be entered from outside the chain
// is a boundary only when its return address lies outside those bounds.

const boundaryHeader = `#include <stdunwind.h>
unwind_tag_declare(shared_error, int);
void lower(void (*)(void));
void nyancc_cb(void);
void jfn(void);
void raiser(void);
int run_catch(void (*)(void));
`

const boundaryA = `#include "shared.h"
#include <stdio.h>
unwind_tag_define(shared_error);
static void note(int *p) { printf("[a%d]", *p); }
void nyancc_cb(void) { [[nyancc::cleanup(note)]] int a = 2; raise(&shared_error, 2); }
void jfn(void) { [[nyancc::cleanup(note)]] int a = 1; raise(&shared_error, 1); }
void raiser(void) { raise(&shared_error, 3); }
int main(void) {
    try { [[nyancc::cleanup(note)]] int m = 9; lower(nyancc_cb); } catch (&shared_error, int v) { printf(" caught %d\n", v); }
    return 0;
}
`

// Without a nyancc main, the tag and the functions come from this object.
const boundaryAHelpers = `#include "shared.h"
#include <stdio.h>
unwind_tag_define(shared_error);
static void note(int *p) { printf("[a%d]", *p); }
void nyancc_cb(void) { [[nyancc::cleanup(note)]] int a = 2; raise(&shared_error, 2); }
void jfn(void) { [[nyancc::cleanup(note)]] int a = 1; raise(&shared_error, 1); }
void raiser(void) { raise(&shared_error, 3); }
`

const boundaryB = `#include "shared.h"
#include <stdio.h>
static void note(int *p) { printf("[b%d]", *p); }
void lower(void (*f)(void)) { [[nyancc::cleanup(note)]] int b = 8; f(); }
int run_catch(void (*f)(void)) {
    try { f(); } catch (&shared_error, int v) { printf(" run_catch %d\n", v); return v; }
    return 0;
}
`

const boundaryNative = `#include <stdlib.h>
void jfn(void);
void raiser(void);
void nyancc_cb(void);
int run_catch(void (*)(void));
static void through_native(void) { raiser(); }
int main(int argc, char **argv) {
    switch (argc > 1 ? atoi(argv[1]) : 0) {
    case 0: jfn(); return 0;
    case 1: return run_catch(nyancc_cb) == 2 ? 0 : 1;
    case 2: return run_catch(through_native);
    }
    return 1;
}
`

func emitBoundaryObject(t *testing.T, dir, name, source string) string {
	t.Helper()
	path := writeExecutableTestSource(t, dir, name+".c", source)
	var object, stderr bytes.Buffer
	if status := run([]string{"-emit-object", "-I", dir, path}, &object, &stderr); status != 0 {
		t.Fatalf("emit %s: %d %q", name, status, &stderr)
	}
	out := filepath.Join(dir, name+".o")
	if err := os.WriteFile(out, object.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestExecutableUnwindBoundary(t *testing.T) {
	driver := setjmpTestDriver(t)
	dir := t.TempDir()
	writeExecutableTestSource(t, dir, "shared.h", boundaryHeader)
	nyanccMain := []string{emitBoundaryObject(t, dir, "a", boundaryA), emitBoundaryObject(t, dir, "b", boundaryB)}
	helpers := []string{emitBoundaryObject(t, dir, "ah", boundaryAHelpers), emitBoundaryObject(t, dir, "bh", boundaryB)}
	nativeSource := writeExecutableTestSource(t, dir, "native.c", boundaryNative)
	link := func(t *testing.T, name string, inputs []string, flags ...string) string {
		t.Helper()
		out := filepath.Join(dir, name)
		args := append(append([]string{}, inputs...), "-o", out, "-pthread")
		if out, err := exec.Command(driver, append(args, flags...)...).CombinedOutput(); err != nil {
			t.Fatalf("link %s: %v\n%s", name, err, out)
		}
		return out
	}
	variants := map[string][]string{
		"default": nil, "static": {"-static"}, "static-pie": {"-static-pie"}, "no-pie": {"-no-pie"},
		"gold": {"-fuse-ld=gold"}, "gc-sections": {"-Wl,--gc-sections"},
	}
	for name, flags := range variants {
		t.Run(name, func(t *testing.T) {
			if name == "gold" {
				if _, err := exec.LookPath("ld.gold"); err != nil {
					t.Skip("gold is not installed")
				}
			}
			// A nyancc main calling a function of another object, which calls a
			// callback through a pointer: nyancc all the way, so the raise passes
			// the second object's frame and runs its clean-up.
			image := link(t, "nyancc-"+name, nyanccMain, flags...)
			got, err := exec.Command(image).CombinedOutput()
			if err != nil || string(got) != "[a2][b8][a9] caught 2\n" {
				t.Errorf("nyancc objects: %v, output %q", err, got)
			}
			// A native main (compiled by the system compiler): a nyancc function
			// it calls is a boundary; a nyancc function with its own try that
			// calls nyancc code through a pointer is not in the way; a native
			// frame between a nyancc try and the raise is.
			native := link(t, "native-"+name, append([]string{nativeSource}, helpers...), flags...)
			stderr, sig := runBailing(t, native, "0")
			if sig.String() != "aborted" || !strings.Contains(stderr, "reached a boundary: 'jfn' was entered from native code") {
				t.Errorf("native main calling jfn: signal %v, stderr %q", sig, stderr)
			}
			if got, err := exec.Command(native, "1").CombinedOutput(); err != nil || string(got) != "[a2] run_catch 2\n" {
				t.Errorf("native main calling run_catch: %v, output %q", err, got)
			}
			stderr, sig = runBailing(t, native, "2")
			if sig.String() != "aborted" || !strings.Contains(stderr, "reached a boundary: 'raiser' was entered from native code") {
				t.Errorf("nyancc try, native frame, nyancc raiser: signal %v, stderr %q", sig, stderr)
			}
		})
	}
}

// A shared object has its own chain (and its own bounds of nyancc_text): nyancc code
// of the executable that the object calls through a pointer is not in the
// object's chain, and a native caller of the object's functions is a boundary.
func TestSharedObjectUnwindBoundary(t *testing.T) {
	driver := setjmpTestDriver(t)
	dir := t.TempDir()
	lib := emitBoundaryObject(t, dir, "lib", `#include <stdunwind.h>
#include <stdio.h>
unwind_tag(int) LE;
static void note(int *p) { printf("[l%d]", *p); }
static void inner(void) { [[nyancc::cleanup(note)]] int x = 7; raise(&LE, 5); }
static void viaptr(void (*f)(void)) { [[nyancc::cleanup(note)]] int y = 6; f(); }
int lib_inside(void) {
    int got = 0;
    try { viaptr(inner); } catch (&LE, int e) { got = e; }
    return got;
}
void lib_raise(void) { inner(); }
void lib_call(void (*f)(void)) { [[nyancc::cleanup(note)]] int z = 4; f(); }
`)
	shared := filepath.Join(dir, "liblib.so")
	if out, err := exec.Command(driver, "-shared", "-fPIC", lib, "-o", shared, "-pthread").CombinedOutput(); err != nil {
		t.Fatalf("link shared: %v\n%s", err, out)
	}
	main := emitBoundaryObject(t, dir, "m", `#include <stdunwind.h>
#include <stdio.h>
#include <stdlib.h>
unwind_tag(int) ME;
int lib_inside(void);
void lib_raise(void);
void lib_call(void (*)(void));
static void raiser(void) { raise(&ME, 1); }
int main(int argc, char **argv) {
    switch (atoi(argv[1])) {
    case 0: printf("%d\n", lib_inside()); return 0;
    case 1: lib_raise(); return 0;
    case 2: try { lib_call(raiser); } catch (&ME, int e) { printf("no\n"); } return 0;
    }
    return 1;
}
`)
	image := filepath.Join(dir, "m")
	if out, err := exec.Command(driver, main, "-o", image, "-L"+dir, "-llib", "-Wl,-rpath,"+dir, "-pthread").CombinedOutput(); err != nil {
		t.Fatalf("link main: %v\n%s", err, out)
	}
	if got, err := exec.Command(image, "0").CombinedOutput(); err != nil || string(got) != "[l7][l6]5\n" {
		t.Errorf("object-internal pointer call: %v %q", err, got)
	}
	// lib_raise is entered by the executable, whose bounds are not the
	// object's: a boundary, so the raise with no handler stops there.
	stderr, sig := runBailing(t, image, "1")
	if sig.String() != "aborted" || !strings.Contains(stderr, "reached a boundary: 'lib_raise' was entered from native code") {
		t.Errorf("executable calling the object: signal %v, stderr %q", sig, stderr)
	}
	stderr, sig = runBailing(t, image, "2")
	if sig.String() != "aborted" || !strings.Contains(stderr, "reached a boundary: 'raiser' was entered from native code") {
		t.Errorf("object calling the executable: signal %v, stderr %q", sig, stderr)
	}
}

// Freestanding programs have one section too: a callback called through a
// pointer is not a boundary, and a raise passes it to a try beyond.
func TestExecutableUnwindFreestandingPointer(t *testing.T) {
	driver := freestandingTestCompiler(t)
	dir := t.TempDir()
	source := writeExecutableTestSource(t, dir, "p.c", `#include <stdunwind.h>
unwind_tag(int) E;
static unsigned long trace;
static void note(int *p) { trace = trace * 10 + (unsigned long)*p; }
static void leaf(void) { [[nyancc::cleanup(note)]] int a = 3; raise(&E, 7); }
static void mid(void (*f)(void)) { [[nyancc::cleanup(note)]] int a = 2; f(); }
static void (*volatile table)(void (*)(void)) = mid;
int exported(void (*f)(void)) { f(); return 0; }
int _start(void) {
    int caught = 0;
    try { [[nyancc::cleanup(note)]] int a = 1; table(leaf); } catch (&E, int v) { caught = v; }
    return caught == 7 && trace == 321 ? 42 : 1;
}
`)
	image := filepath.Join(dir, "p")
	var stdout, stderr bytes.Buffer
	if status := run([]string{"-ffreestanding", "-nostdlib", "-o", image, "-cc", driver, source}, &stdout, &stderr); status != 0 {
		t.Fatalf("compile returned %d, stderr %q", status, &stderr)
	}
	if status := runFreestandingImage(t, image); status != 42 {
		t.Errorf("image returned %d, want 42", status)
	}
}
