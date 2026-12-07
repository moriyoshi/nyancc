//go:build linux

package main

import (
	"bytes"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// setjmp and longjmp, user contexts and the unwind chain on 386 (nyanjit's
// checkpoint and resume primitives with a 386 target built on a 64-bit
// host; docs/PLAN-386.md). The differential programs print through put().

// compare reports the first difference of two outputs.
func compareOutput(t *testing.T, what string, got, want []byte, gotStatus, wantStatus int) {
	t.Helper()
	if len(want) == 0 {
		t.Fatalf("%s: the oracle printed nothing", what)
	}
	if bytes.Equal(got, want) && gotStatus == wantStatus {
		return
	}
	gl, wl := strings.Split(string(got), "\n"), strings.Split(string(want), "\n")
	for i := 0; i < len(gl) && i < len(wl); i++ {
		if gl[i] != wl[i] {
			t.Fatalf("%s: output differs at line %d: nyancc %q, oracle %q (%d and %d lines, status %d and %d)", what, i+1, gl[i], wl[i], len(gl), len(wl), gotStatus, wantStatus)
		}
	}
	t.Fatalf("%s: output differs in length or status: nyancc %d lines (status %d), oracle %d lines (status %d)", what, len(gl), gotStatus, len(wl), wantStatus)
}

// freestanding builds a freestanding nyancc executable of the sources.
func (e *i386Env) freestanding(t *testing.T, image string, sources ...string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	args := append([]string{"-std=gnu23", "-ffreestanding", "-nostdlib", "-target", "386", "-cc", e.cc, "-o", image}, sources...)
	if status := run(args, &stdout, &stderr); status != 0 {
		t.Fatalf("nyancc %v returned %d: %s%s", args, status, &stdout, &stderr)
	}
}

// hostedBuild builds a hosted nyancc executable.
func (h *i386Hosted) hostedBuild(t *testing.T, image string, extra []string, sources ...string) {
	t.Helper()
	h.nyancc(t, image, append([]string{"-std=gnu23", "-I", i386Dir}, extra...), sources...)
}

// A program of setjmp and longjmp: freestanding (against gcc's build with a
// small assembly setjmp, there being no libc) and hosted (against glibc's).
func TestI386SetjmpDifferential(t *testing.T) {
	env := i386Tools(t)
	dir := t.TempDir()
	nc := filepath.Join(dir, "nc")
	env.freestanding(t, nc, filepath.Join(i386Dir, "setjmp.c"), filepath.Join(i386Dir, "start.c"))
	var objects []string
	for _, unit := range []string{"setjmp.c", "sys.c", "refstring.c", "setjmp_oracle.S"} {
		object := filepath.Join(dir, unit+".o")
		env.gccObject(t, object, filepath.Join(i386Dir, unit))
		objects = append(objects, object)
	}
	gcc := filepath.Join(dir, "gcc")
	env.link(t, gcc, objects...)
	want, wantStatus := env.execute(t, gcc)
	got, status := env.execute(t, nc)
	compareOutput(t, "freestanding", got, want, status, wantStatus)

	h := i386HostedTools(t)
	source := filepath.Join(i386Dir, "hosted", "setjmp.c")
	hosted, oracle := filepath.Join(dir, "hosted"), filepath.Join(dir, "oracle")
	h.hostedBuild(t, hosted, nil, source)
	h.gccBuild(t, oracle, "-I"+i386Dir, source)
	want, wantStatus = h.run32(t, oracle)
	got, status = h.run32(t, hosted)
	compareOutput(t, "hosted", got, want, status, wantStatus)
}

// Signal masks, libc's longjmp on a nyancc buffer and the reverse, a jump out
// of glibc's qsort, and the guards that stop the program.
func TestI386SetjmpHosted(t *testing.T) {
	h := i386HostedTools(t)
	dir := t.TempDir()
	object, partner, image := filepath.Join(dir, "more.o"), filepath.Join(dir, "gcc.o"), filepath.Join(dir, "more")
	var stdout, stderr bytes.Buffer
	args := []string{"-std=gnu23", "-c", "-target", "386", "-o", object, filepath.Join(i386Dir, "hosted", "setjmp_more.c")}
	if status := run(args, &stdout, &stderr); status != 0 {
		t.Fatalf("nyancc %v returned %d: %s%s", args, status, &stdout, &stderr)
	}
	if _, err := h.output(t, h.gcc, append(append([]string(nil), h.gccArgs...), "-w", "-fno-pic", "-c", "-o", partner, filepath.Join(i386Dir, "hosted", "setjmp_gcc.c"))...); err != nil {
		t.Fatal(err)
	}
	if _, err := h.output(t, h.gcc, append(append([]string(nil), h.gccArgs...), "-no-pie", "-o", image, object, partner)...); err != nil {
		t.Fatalf("link: %v", err)
	}
	out, status := h.run32(t, image)
	const want = `libc buffer, libc longjmp: 31
blocked before jump: 1
after saved-mask jump: 0
after plain jump: 1
libc longjmp on a nyancc buffer: 9
longjmp out of qsort: 77
`
	if status != 0 || string(out) != want {
		t.Errorf("status %d, output:\n%s\nwant\n%s", status, out, want)
	}
	for _, tc := range []struct{ arg, message string }{
		{"1", "longjmp: the function that called setjmp has already returned"},
		{"2", "longjmp: jmp_buf not created by nyancc's setjmp"},
		{"3", "longjmp: jmp_buf not created by nyancc's setjmp"},
		{"5", "native longjmp would skip 1 clean-up scope: 'scoped_callback'"},
	} {
		stderr, status := h.stderrOf(t, image, tc.arg)
		if status == 0 || !strings.Contains(stderr, tc.message) {
			t.Errorf("case %s: status %d, stderr %q, want %q", tc.arg, status, stderr, tc.message)
		}
	}
}

// A libc jump over nyancc frames with no clean-up scope is allowed (the
// chain's check reads the stack pointer from glibc's mangled buffer).
func TestI386SetjmpNativeJump(t *testing.T) {
	h := i386HostedTools(t)
	dir := t.TempDir()
	object, partner, image := filepath.Join(dir, "more.o"), filepath.Join(dir, "gcc.o"), filepath.Join(dir, "more")
	var stdout, stderr bytes.Buffer
	args := []string{"-std=gnu23", "-c", "-target", "386", "-o", object, filepath.Join(i386Dir, "hosted", "setjmp_more.c")}
	if status := run(args, &stdout, &stderr); status != 0 {
		t.Fatalf("nyancc %v returned %d: %s%s", args, status, &stdout, &stderr)
	}
	if _, err := h.output(t, h.gcc, append(append([]string(nil), h.gccArgs...), "-w", "-fno-pic", "-c", "-o", partner, filepath.Join(i386Dir, "hosted", "setjmp_gcc.c"))...); err != nil {
		t.Fatal(err)
	}
	if _, err := h.output(t, h.gcc, append(append([]string(nil), h.gccArgs...), "-no-pie", "-o", image, object, partner)...); err != nil {
		t.Fatalf("link: %v", err)
	}
	out, status := h.execute(t, image, "6")
	if status != 0 || string(out) != "41\n" {
		t.Errorf("status %d, output %q, want 41", status, out)
	}
}

// stderrOf runs an image with one argument and returns standard error.
func (h *i386Hosted) stderrOf(t *testing.T, image string, arg string) (string, int) {
	t.Helper()
	t.Setenv("NYANCC_HOSTED_TEST", "ok")
	var stderr bytes.Buffer
	cmd := exec.Command(image, arg)
	cmd.Stderr = &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) && h.qemu != "" {
		stderr.Reset()
		cmd = exec.Command(h.qemu, image, arg)
		cmd.Stderr = &stderr
		err = cmd.Run()
	}
	switch {
	case err == nil:
		return stderr.String(), 0
	case errors.As(err, &exit):
		status := exit.ExitCode()
		if status < 0 {
			status = 128 + int(exit.Sys().(interface{ Signal() syscall.Signal }).Signal())
		}
		return stderr.String(), status
	}
	t.Fatalf("run %s: %v", image, err)
	return "", 0
}

// User contexts: hosted against glibc's, freestanding against glibc's output.
func TestI386ContextDifferential(t *testing.T) {
	h := i386HostedTools(t)
	dir := t.TempDir()
	source := filepath.Join(i386Dir, "hosted", "context.c")
	hosted, oracle, free := filepath.Join(dir, "hosted"), filepath.Join(dir, "oracle"), filepath.Join(dir, "free")
	h.hostedBuild(t, hosted, nil, source)
	h.gccBuild(t, oracle, "-I"+i386Dir, source)
	want, wantStatus := h.run32(t, oracle)
	got, status := h.run32(t, hosted)
	compareOutput(t, "hosted", got, want, status, wantStatus)
	h.freestanding(t, free, filepath.Join(i386Dir, "context.c"), filepath.Join(i386Dir, "start.c"))
	got, status = h.execute(t, free)
	compareOutput(t, "freestanding", got, want, status, wantStatus)
}

// The signal mask across contexts, and the guards.
func TestI386ContextHosted(t *testing.T) {
	h := i386HostedTools(t)
	dir := t.TempDir()
	source := filepath.Join(i386Dir, "hosted", "context_more.c")
	image := filepath.Join(dir, "more")
	h.hostedBuild(t, image, nil, source)
	out, status := h.run32(t, image)
	const want = `blocked before setcontext: 1
after setcontext: 0
in context, USR1 blocked: 1
back in main, USR1 blocked: 0
`
	if status != 0 || string(out) != want {
		t.Errorf("status %d, output:\n%s\nwant\n%s", status, out, want)
	}
	for _, tc := range []struct{ arg, message string }{
		{"1", "the context has finished"},
		{"2", "uc_stack.ss_size is too small"},
		{"3", "the jmp_buf was saved in another context"},
		{"4", "the context was not filled in by nyancc's getcontext"},
	} {
		stderr, status := h.stderrOf(t, image, tc.arg)
		if status == 0 || !strings.Contains(stderr, tc.message) {
			t.Errorf("case %s: status %d, stderr %q, want %q", tc.arg, status, stderr, tc.message)
		}
	}
}

// The unwind chain: hosted and freestanding images print what the same source
// prints when nyancc builds it for the host. The hosted program also sorts
// with the bundled unwind-safe qsort, whose comparator raises.
func TestI386UnwindDifferential(t *testing.T) {
	skipOnILP32Host(t)
	h := i386HostedTools(t)
	dir := t.TempDir()
	source := filepath.Join(i386Dir, "hosted", "unwind.c")
	build := func(name string, defines ...string) []byte {
		image := filepath.Join(dir, name)
		args := append(append([]string{"-std=gnu23", "-I", i386Dir}, defines...), "-o", image, source)
		var stdout, stderr bytes.Buffer
		if status := run(args, &stdout, &stderr); status != 0 {
			t.Fatalf("nyancc %v returned %d: %s%s", args, status, &stdout, &stderr)
		}
		out, status := h.execute(t, image)
		if status != 0 {
			t.Fatalf("the host build of %s exited with %d", name, status)
		}
		return out
	}
	want := build("host")
	hosted := filepath.Join(dir, "hosted")
	h.hostedBuild(t, hosted, nil, source)
	got, status := h.run32(t, hosted)
	compareOutput(t, "hosted", got, want, status, 0)

	free := filepath.Join(dir, "free")
	h.freestanding(t, free, filepath.Join(i386Dir, "unwind.c"), filepath.Join(i386Dir, "start.c"))
	got, status = h.execute(t, free)
	compareOutput(t, "freestanding", got, build("hostfree", "-DUNWIND_NO_QSORT=1"), status, 0)
}
