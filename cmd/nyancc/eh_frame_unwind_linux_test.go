//go:build linux

package main

import (
	"bytes"
	"debug/elf"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// libgcc's unwinder and glibc's backtrace() walk through nyancc's frames with
// the .eh_frame of the object (docs/IMPLEMENTATION_DEFINED.md, ".eh_frame").
// The program is a chain of nyancc functions of the frame shapes that matter:
// a frame of 30000 bytes (probed), alloca, a VLA, ten values kept across a call
// (callee-saved registers), a leaf that faults, and a libc sort calling back
// into nyancc code, with the trace taken by plain GCC code.

const ehNyancc = `
#include <alloca.h>
#include <stdlib.h>
#include <string.h>
#include <stdio.h>
void trace_probe(void);
void install_segv(void);

int n_cmp(const void *x, const void *y) { trace_probe(); return 0; }
long n_d(long n) {
    long arr[2] = { n, 1 };
    qsort(arr, 2, sizeof arr[0], n_cmp);
    return arr[0];
}
long n_c(long n) {
    long a = n + 1, b = n + 2, c = n + 3, d = n + 4, e = n + 5, f = n + 6, g = n + 7, h = n + 8, i = n + 9, j = n + 10;
    long r = n_d(n);
    return r + a * b + c * d + e * f + g * h + i * j;
}
long n_b2(volatile long n) {
    int v[(n & 7) + 4];
    for (int k = 0; k < (n & 7) + 4; k++) v[k] = (int)n + k;
    long r = n_c(n);
    return r + v[(n & 3) + 1];
}
long n_b(volatile long n) {
    char *p = alloca((n & 31) + 64);
    memset(p, 3, (n & 31) + 64);
    long r = n_b2(n);
    return r + p[5];
}
long n_a(volatile long n) {
    char buf[30000];
    memset(buf, (int)n, sizeof buf);
    long r = n_b(n);
    return r + buf[n + 1000];
}
long n_leaf(long *p) { return *p; }
long n_leaf_caller(long *p) { return n_leaf(p) + 1; }
int main(int argc, char **argv) {
    if (argc > 1 && !strcmp(argv[1], "segv")) { install_segv(); return (int)n_leaf_caller(0); }
    long r = n_a(3);
    printf("done %ld\n", r > 0);
    return 0;
}
`

const ehHelper = `
#define _GNU_SOURCE
#include <dlfcn.h>
#include <execinfo.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <unistd.h>
#include <unwind.h>

static void show(const char *kind, unsigned long ip, unsigned long cfa) {
    Dl_info info;
    unsigned long base = 0;
    const char *name = "?";
    if (dladdr((void *)(ip - 1), &info)) {
        base = (unsigned long)info.dli_fbase;
        if (info.dli_sname) name = info.dli_sname;
    }
    fprintf(stderr, "%s %lx %lx %lx %s\n", kind, ip, ip - base, cfa, name);
}

static _Unwind_Reason_Code step(struct _Unwind_Context *ctx, void *arg) {
    unsigned long ip = _Unwind_GetIP(ctx);
    if (ip) show("U", ip, _Unwind_GetCFA(ctx));
    return _URC_NO_REASON;
}

void trace_probe(void) {
    _Unwind_Backtrace(step, 0);
    void *frames[64];
    int n = backtrace(frames, 64);
    for (int i = 0; i < n; i++) show("B", (unsigned long)frames[i], 0);
    fprintf(stderr, "END\n");
}

static void on_segv(int sig, siginfo_t *info, void *ctx) {
    trace_probe();
    _exit(0);
}

void install_segv(void) {
    struct sigaction sa = { 0 };
    sa.sa_sigaction = on_segv;
    sa.sa_flags = SA_SIGINFO;
    sigaction(SIGSEGV, &sa, 0);
}
`

type tracedFrame struct {
	kind string
	pc   uint64
	off  uint64
	cfa  uint64
	name string
}

var traceLine = regexp.MustCompile(`^([UB]) ([0-9a-f]+) ([0-9a-f]+) ([0-9a-f]+) (\S+)$`)

func parseTrace(t *testing.T, stderr string) (u, b []tracedFrame) {
	t.Helper()
	for _, line := range strings.Split(stderr, "\n") {
		m := traceLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		f := tracedFrame{kind: m[1], name: m[5]}
		f.pc, _ = strconv.ParseUint(m[2], 16, 64)
		f.off, _ = strconv.ParseUint(m[3], 16, 64)
		f.cfa, _ = strconv.ParseUint(m[4], 16, 64)
		if f.kind == "U" {
			u = append(u, f)
		} else {
			b = append(b, f)
		}
	}
	return
}

// nyancc names the frames of one source function by the symbols of its
// pieces ($body$f, $frame$$body$f, the entry f).
func sourceFunction(symbol string) string {
	symbol = strings.TrimPrefix(symbol, "$frame$")
	symbol = strings.TrimPrefix(symbol, "$body$")
	return symbol
}

// resolver maps a frame's offset in the executable to the function symbol
// that contains it (the static symbol table has the local pieces too).
type resolver struct {
	functions []elf.Symbol
}

func newResolver(t *testing.T, path string) *resolver {
	t.Helper()
	f, err := elf.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	symbols, err := f.Symbols()
	if err != nil {
		t.Fatal(err)
	}
	var r resolver
	for _, s := range symbols {
		if elf.ST_TYPE(s.Info) == elf.STT_FUNC && s.Size != 0 {
			r.functions = append(r.functions, s)
		}
	}
	return &r
}

func (r *resolver) name(off uint64) string {
	for _, s := range r.functions {
		if off >= s.Value && off < s.Value+s.Size {
			return sourceFunction(s.Name)
		}
	}
	return ""
}

// chain keeps the nyancc functions of a trace in order, one entry for each
// run of frames of one function.
func (r *resolver) chain(frames []tracedFrame) []string {
	var out []string
	for _, f := range frames {
		name := r.name(f.off - 1)
		if !strings.HasPrefix(name, "n_") && name != "main" {
			continue
		}
		if len(out) == 0 || out[len(out)-1] != name {
			out = append(out, name)
		}
	}
	return out
}

func ehHostDriver(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("requires a Linux amd64 or arm64 host")
	}
	driver, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("system compiler driver unavailable")
	}
	skipForeignCompiler(t, driver)
	return driver
}

func buildEHProgram(t *testing.T, driver, dir string, nyanccFlags ...string) string {
	t.Helper()
	src := writeExecutableTestSource(t, dir, "chain.c", ehNyancc)
	helper := writeExecutableTestSource(t, dir, "helper.c", ehHelper)
	object := filepath.Join(dir, "chain.o")
	args := append([]string{"-c", "-std=gnu23", "-o", object}, nyanccFlags...)
	if _, stderr, status := runCLI(t, append(args, src)...); status != 0 {
		t.Fatalf("nyancc -c: %d: %s", status, stderr)
	}
	helperObject := filepath.Join(dir, "helper.o")
	if out, err := exec.Command(driver, "-O0", "-fno-omit-frame-pointer", "-c", helper, "-o", helperObject).CombinedOutput(); err != nil {
		t.Fatalf("compile helper: %v\n%s", err, out)
	}
	program := filepath.Join(dir, "chain")
	if out, err := exec.Command(driver, "-rdynamic", "-o", program, object, helperObject).CombinedOutput(); err != nil {
		t.Fatalf("link: %v\n%s", err, out)
	}
	return program
}

var ehExpectedChain = []string{"n_cmp", "n_d", "n_c", "n_b2", "n_b", "n_a", "main"}

func TestEHFrameBacktraceThroughNyanccFrames(t *testing.T) {
	driver := ehHostDriver(t)
	dir := t.TempDir()
	program := buildEHProgram(t, driver, dir)
	res := newResolver(t, program)

	cmd := exec.Command(program)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if out, err := cmd.Output(); err != nil || string(out) != "done 1\n" {
		t.Fatalf("run: %v, %q", err, out)
	}
	u, b := parseTrace(t, stderr.String())
	if len(u) == 0 || len(b) == 0 {
		t.Fatalf("no trace: %s", stderr.String())
	}
	for _, c := range []struct {
		kind   string
		frames []tracedFrame
	}{{"_Unwind_Backtrace", u}, {"backtrace()", b}} {
		got := res.chain(c.frames)
		// The sort is glibc's or the bundled one: n_cmp is called from
		// inside either, then n_d, and so on up to main.
		want := ehExpectedChain
		if !slices.Equal(got, want) {
			t.Errorf("%s: nyancc frames %v, want %v\n%s", c.kind, got, want, stderr.String())
		}
	}
	// The frames above main are libc's and the walk ends: the trace holds
	// the frames of the nyancc chain and the libc ones, and the CFAs of
	// _Unwind_Backtrace's walk only grow.
	for i := 1; i < len(u); i++ {
		if u[i].cfa < u[i-1].cfa {
			t.Errorf("CFA of frame %d (%#x) below the one of frame %d (%#x)", i, u[i].cfa, i-1, u[i-1].cfa)
		}
	}
	// A frame of 30000 bytes lies between n_a and n_b (probed prologue):
	// its CFA is at least that far from its callee's.
	var cfaOf = map[string]uint64{}
	for _, f := range u {
		if name := res.name(f.off - 1); name != "" {
			cfaOf[name] = f.cfa
		}
	}
	if cfaOf["n_a"]-cfaOf["n_b"] < 30000 {
		t.Errorf("CFA of n_a %#x is less than 30000 bytes above n_b's %#x", cfaOf["n_a"], cfaOf["n_b"])
	}
	t.Logf("%s", stderr.String())
}

// The leaf n_leaf faults at its first instruction: the signal handler's trace
// crosses the signal frame and continues with the FDE of the leaf.
func TestEHFrameBacktraceFromSignalInLeaf(t *testing.T) {
	driver := ehHostDriver(t)
	dir := t.TempDir()
	program := buildEHProgram(t, driver, dir)
	res := newResolver(t, program)
	cmd := exec.Command(program, "segv")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("run: %v\n%s", err, stderr.String())
	}
	u, b := parseTrace(t, stderr.String())
	want := []string{"n_leaf", "n_leaf_caller", "main"}
	for kind, frames := range map[string][]tracedFrame{"_Unwind_Backtrace": u, "backtrace()": b} {
		var got []string
		for _, f := range frames {
			// The faulting PC is the frame's own, not a return address.
			name := res.name(f.off)
			if f.off != 0 && (name == "n_leaf" || name == "n_leaf_caller" || name == "main") {
				got = append(got, name)
			} else if name2 := res.name(f.off - 1); name2 == "n_leaf_caller" || name2 == "main" {
				got = append(got, name2)
			}
		}
		got = slices.Compact(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v\n%s", kind, got, want, stderr.String())
		}
	}
	t.Logf("%s", stderr.String())
}

// The same program through the -o driver: linked with the compiler driver,
// the executable has .eh_frame_hdr and PT_GNU_EH_FRAME, and the trace uses
// glibc's backtrace() alone.
const ehPureProgram = `
int backtrace(void **, int);
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
long n_leaf(long x) { return x * 3; }
long n_four(long n) {
    long a = n + 1, b = n + 2, c = n + 3, d = n + 4, e = n + 5, f = n + 6, g = n + 7;
    void *frames[32];
    int count = backtrace(frames, 32);
    for (int i = 0; i < count; i++) fprintf(stderr, "B %lx\n", (unsigned long)frames[i]);
    fprintf(stderr, "M %lx\n", (unsigned long)&n_four);
    return n + a * b + c * d + e * f + g;
}
long n_three(long n) { char buf[9000]; memset(buf, 1, sizeof buf); return n_four(n) + buf[n]; }
long n_two(volatile long n) { int v[(n & 3) + 2]; v[0] = 1; return n_three(n) + v[0]; }
long n_one(long n) { return n_two(n) + n_leaf(1); }
int main(void) { return n_one(2) < 0; }
`

func TestEHFrameExecutableHasHeaderAndBacktrace(t *testing.T) {
	driver := ehHostDriver(t)
	dir := t.TempDir()
	src := writeExecutableTestSource(t, dir, "pure.c", ehPureProgram)
	program := filepath.Join(dir, "pure")
	if _, stderr, status := runCLI(t, "-o", program, "-cc", driver, src); status != 0 {
		t.Fatalf("nyancc -o: %d: %s", status, stderr)
	}
	f, err := elf.Open(program)
	if err != nil {
		t.Fatal(err)
	}
	var hdr bool
	for _, p := range f.Progs {
		hdr = hdr || p.Type == elf.PT_GNU_EH_FRAME
	}
	if !hdr || f.Section(".eh_frame_hdr") == nil || f.Section(".eh_frame") == nil {
		t.Fatalf("PT_GNU_EH_FRAME %v, .eh_frame_hdr %v", hdr, f.Section(".eh_frame_hdr") != nil)
	}
	f.Close()
	cmd := exec.Command(program)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("run: %v\n%s", err, stderr.String())
	}
	var frames []uint64
	var marker uint64
	for _, line := range strings.Split(stderr.String(), "\n") {
		var v uint64
		if _, err := fmt.Sscanf(line, "B %x", &v); err == nil {
			frames = append(frames, v)
		} else if _, err := fmt.Sscanf(line, "M %x", &v); err == nil {
			marker = v
		}
	}
	res := newResolver(t, program)
	f2, _ := elf.Open(program)
	static := uint64(0)
	for _, s := range res.functions {
		if s.Name == "n_four" {
			static = s.Value
		}
	}
	f2.Close()
	slide := marker - static
	var chain []string
	for _, pc := range frames {
		name := res.name(pc - slide - 1)
		if strings.HasPrefix(name, "n_") || name == "main" {
			if len(chain) == 0 || chain[len(chain)-1] != name {
				chain = append(chain, name)
			}
		}
	}
	if want := []string{"n_four", "n_three", "n_two", "n_one", "main"}; !slices.Equal(chain, want) {
		t.Errorf("chain %v, want %v\n%s", chain, want, stderr.String())
	}
	_ = os.Remove
}

// The control: with -fno-asynchronous-unwind-tables the object has no
// .eh_frame, and the walk stops at the first nyancc frame (the test above
// measures the feature, not libgcc's use of frame pointers).
func TestEHFrameFlagOffStopsTheUnwinder(t *testing.T) {
	driver := ehHostDriver(t)
	dir := t.TempDir()
	program := buildEHProgram(t, driver, dir, "-fno-asynchronous-unwind-tables")
	f, err := elf.Open(program)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range f.Sections {
		if s.Name == ".eh_frame" {
			data, _ := s.Data()
			// Only the C runtime and the helper have frame information.
			if len(data) == 0 {
				t.Fatal("empty .eh_frame")
			}
		}
	}
	f.Close()
	res := newResolver(t, program)
	cmd := exec.Command(program)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	_ = cmd.Run()
	u, _ := parseTrace(t, stderr.String())
	if got := res.chain(u); slices.Equal(got, ehExpectedChain) || slices.Contains(got, "main") {
		t.Errorf("unwound through nyancc frames without tables: %v\n%s", got, stderr.String())
	}
}

// A freestanding static image has .eh_frame_hdr too (dl_iterate_phdr based
// lookups, gdb and perf find the FDEs through it), and the process entry, with
// no caller, marks the end of the stack.
func TestEHFrameFreestandingImage(t *testing.T) {
	driver := freestandingTestCompiler(t)
	readelf, err := exec.LookPath("readelf")
	if err != nil {
		t.Skip("readelf unavailable")
	}
	dir := t.TempDir()
	source := writeExecutableTestSource(t, dir, "start.c", `
long ext(long);
long leaf(long a) { return a + 1; }
long deep(long a) { char buf[9000]; buf[a] = 1; return ext(a) + buf[1] + leaf(a); }
int _start(void) { return (int)deep(2); }
long ext(long x) { return x; }
`)
	image := filepath.Join(dir, "image")
	if _, stderr, status := runCLI(t, "-ffreestanding", "-nostdlib", "-o", image, "-cc", driver, source); status != 0 {
		t.Fatalf("link: %d: %s", status, stderr)
	}
	f, err := elf.Open(image)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var hdr bool
	for _, p := range f.Progs {
		hdr = hdr || p.Type == elf.PT_GNU_EH_FRAME
	}
	if !hdr || f.Section(".eh_frame_hdr") == nil || f.Section(".eh_frame") == nil {
		t.Fatalf("PT_GNU_EH_FRAME %v, .eh_frame_hdr %v, .eh_frame %v", hdr, f.Section(".eh_frame_hdr") != nil, f.Section(".eh_frame") != nil)
	}
	symbols, _ := f.Symbols()
	address := map[string]uint64{}
	for _, s := range symbols {
		address[s.Name] = s.Value
	}
	out, err := exec.Command(readelf, "--debug-dump=frames", image).CombinedOutput()
	if err != nil {
		t.Fatalf("readelf: %v\n%s", err, out)
	}
	blocks := strings.Split(string(out), "\n\n")
	block := func(name string) string {
		needle := fmt.Sprintf("pc=%016x", address[name])
		for _, b := range blocks {
			if strings.Contains(b, needle) {
				return b
			}
		}
		return ""
	}
	start := block("__nyancc_freestanding_start")
	if !strings.Contains(start, "DW_CFA_undefined") {
		t.Errorf("the process entry's FDE does not end the stack:\n%s", start)
	}
	if deep := block("deep"); !strings.Contains(deep, "DW_CFA_def_cfa_offset") {
		t.Errorf("no FDE of deep:\n%s", deep)
	}
	if block("leaf") == "" {
		t.Error("no FDE of leaf")
	}
}

// On 386 there is no hosted link yet: the freestanding image is checked
// with the 32-bit readelf (and qemu-i386, in the other 386 tests, runs it).
func TestEHFrame386Image(t *testing.T) {
	env := i386Tools(t)
	dir := t.TempDir()
	image := filepath.Join(dir, "image")
	env.nyanccBuild(t, image, filepath.Join(i386Dir, "ints.c"), filepath.Join(i386Dir, "start.c"))
	f, err := elf.Open(image)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var hdr bool
	for _, p := range f.Progs {
		hdr = hdr || p.Type == elf.PT_GNU_EH_FRAME
	}
	if !hdr || f.Section(".eh_frame_hdr") == nil {
		t.Fatalf("no PT_GNU_EH_FRAME (%v) or .eh_frame_hdr", hdr)
	}
	out, err := env.output(t, env.readelf, "--debug-dump=frames", image)
	if err != nil {
		t.Fatalf("readelf: %v\n%s", err, out)
	}
	if n := strings.Count(out, " FDE cie="); n < 10 {
		t.Errorf("%d FDEs in the 386 image", n)
	}
	if !strings.Contains(out, "DW_CFA_undefined: r8 (eip)") {
		t.Errorf("the 386 process entry does not end the stack:\n%s", out)
	}
}
