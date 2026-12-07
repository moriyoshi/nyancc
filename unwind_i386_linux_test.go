//go:build linux && (amd64 || arm64)

package nyancc

// The unwind, longjmp and context case tables of this package, run on 386:
// each program is emitted as a hosted ELF32 object, linked with the i386
// glibc of scripts/i386-sysroot.sh, and run under qemu-i386. A guard failure
// ends the process, so the checks are those of checkUnwindCase (output,
// status and the one-line message). Without the toolchain the tests skip.

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

type i386Run struct {
	gcc, qemu, sysroot string
}

func i386RunTools(t *testing.T) *i386Run {
	t.Helper()
	dir := os.Getenv("NYANCC_I386_DIR")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".cache", "nyancc-i386")
	}
	r := &i386Run{gcc: filepath.Join(dir, "ccbin", "gcc32"), sysroot: filepath.Join(dir, "sysroot", "usr", "i686-linux-gnu")}
	if _, err := os.Stat(r.gcc); err != nil {
		t.Skip("no hosted gcc -m32 wrapper (scripts/i386-sysroot.sh)")
	}
	q, err := exec.LookPath("qemu-i386")
	if err != nil {
		t.Skip("qemu-i386 unavailable")
	}
	r.qemu = q
	return r
}

// run386 emits, links and runs one program; a compile error is reported like
// the JIT child's: status 250 and "COMPILE ERROR" on standard error.
func (r *i386Run) run(t *testing.T, source string, env []string) unwindResult {
	t.Helper()
	options := SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}
	for _, e := range env {
		switch e {
		case "NYANCC_UNWIND_LONGJMP=1":
			options.UnwindLongjmp = true
		case "NYANCC_UCONTEXT_NO_SIGMASK=1":
			options.UContextNoSigmask = true
		case "":
		default:
			t.Skipf("environment %q is for the JIT's child process", e)
		}
	}
	object, err := EmitObjectUnits([]TranslationUnit{{Source: source, Options: options}}, compile.TargetSpec{Architecture: "386"}, abi.C)
	if err != nil {
		return unwindResult{stderr: fmt.Sprintf("COMPILE ERROR: %v\n", err), code: 250}
	}
	dir := t.TempDir()
	obj, exe := filepath.Join(dir, "p.o"), filepath.Join(dir, "p")
	if err := os.WriteFile(obj, object, 0o600); err != nil {
		t.Fatal(err)
	}
	link := exec.Command(r.gcc, "-no-pie", "-o", exe, obj, "-Wl,--eh-frame-hdr", "-pthread", "-lm")
	if out, err := link.CombinedOutput(); err != nil {
		t.Fatalf("link: %v\n%s", err, out)
	}
	cmd := exec.Command(r.qemu, exe)
	cmd.Env = append(os.Environ(), "QEMU_LD_PREFIX="+r.sysroot)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		code := 0
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			code = exit.ExitCode()
			if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
				code = 128 + int(status.Signal())
			}
		} else if err != nil {
			code = -1
		}
		return unwindResult{stdout.String(), stderr.String(), code}
	case <-time.After(60 * time.Second):
		cmd.Process.Kill()
		t.Fatalf("timeout (a hang is a failed guard)\n%s", stdout.String())
	}
	return unwindResult{}
}

// the status the JIT child reports when main returns without exiting is 252:
// a program here exits normally, so 0 is success.
func check386Case(t *testing.T, r *i386Run, tc unwindCase) {
	t.Helper()
	res := r.run(t, tc.source, tc.env)
	if tc.bail != "" {
		if res.code == 0 {
			t.Fatalf("expected the guard to stop the program, got status 0\nstdout: %s\nstderr: %s", res.stdout, res.stderr)
		}
		if !strings.Contains(res.stderr, tc.bail) {
			t.Errorf("stderr lacks %q:\n%s", tc.bail, firstLines(res.stderr, 3))
		}
		if tc.want != "" && res.stdout != tc.want {
			t.Errorf("stdout before the failure = %q, want %q", res.stdout, tc.want)
		}
		if tc.forbid != "" && strings.Contains(res.stdout, tc.forbid) {
			t.Errorf("stdout contains %q: %q", tc.forbid, res.stdout)
		}
		return
	}
	if res.code != 0 {
		t.Fatalf("status %d\nstdout: %s\nstderr: %s", res.code, res.stdout, firstLines(res.stderr, 5))
	}
	if res.stdout != tc.want {
		t.Errorf("stdout = %q, want %q", res.stdout, tc.want)
	}
}

// i386Skips lists cases that the 386 build cannot run, with the reason.
var i386Skips = map[string]string{
	"match-by-tag-and-payload":                     "the program raises a long of 123456789012: long is 32 bits on 386",
	"threads-run-their-own-coroutines":             "a function with 32 KiB of stack areas: NyanJIT's 386 backend limits the areas of one frame to 16 KiB (spill storage, 4096 words)",
	"ping-pong-100000-switches":                    "the program sums to 5000050000 in a long: long is 32 bits on 386",
	"signal-mask-restored-by-set-and-swap-context": "the program reads the mask with the x86-64 system call number and an 8-byte long (hosted/context_more.c does it for 386)",
}

func TestUnwindCases386(t *testing.T) {
	r := i386RunTools(t)
	for _, tc := range unwindCases {
		t.Run(tc.name, func(t *testing.T) {
			if why := i386Skips[tc.name]; why != "" {
				t.Skip(why)
			}
			check386Case(t, r, tc)
		})
	}
}

func TestUnwindLongjmpCases386(t *testing.T) {
	r := i386RunTools(t)
	for _, tc := range longjmpCases {
		t.Run(tc.name, func(t *testing.T) {
			if why := i386Skips[tc.name]; why != "" {
				t.Skip(why)
			}
			check386Case(t, r, tc)
		})
	}
}

func TestContextCases386(t *testing.T) {
	r := i386RunTools(t)
	for _, tc := range contextCases {
		t.Run(tc.name, func(t *testing.T) {
			if why := i386Skips[tc.name]; why != "" {
				t.Skip(why)
			}
			check386Case(t, r, tc)
		})
	}
}
