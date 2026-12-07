//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

var returnsTwiceCaseName = regexp.MustCompile(`(?m)^int ([ct]\d+_\w+)\(void\) *\{`)

func compileReturnsTwice(t testing.TB, source string, blunt bool, flavor abi.Flavor) *Program {
	t.Helper()
	p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders(), BluntReturnsTwiceMemory: blunt}}}, compile.TargetSpec{}, flavor)
	if err != nil {
		t.Fatalf("compile (blunt=%v): %v", blunt, err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

// runCorpus calls every case of the source and returns the results by name.
func runCorpus(t testing.TB, source string, blunt bool, flavor abi.Flavor) (names []string, results map[string]int32) {
	t.Helper()
	p := compileReturnsTwice(t, source, blunt, flavor)
	results = map[string]int32{}
	for _, m := range returnsTwiceCaseName.FindAllStringSubmatch(source, -1) {
		got, err := p.Call(m[1])
		if err != nil {
			t.Fatalf("call %s (blunt=%v): %v", m[1], blunt, err)
		}
		names = append(names, m[1])
		results[m[1]] = int32(got)
	}
	return names, results
}

// gccCorpus builds the plain-C source with gcc -O0 and parses its output.
func gccCorpus(t testing.TB, source string, names []string) (map[string]int32, bool) {
	t.Helper()
	if gccErr != nil {
		return nil, false
	}
	var main strings.Builder
	main.WriteString("#include <stdio.h>\n")
	main.WriteString(source)
	main.WriteString("\nint main(void) {\n")
	for _, n := range names {
		fmt.Fprintf(&main, "    printf(\"%s %%d\\n\", %s());\n", n, n)
	}
	main.WriteString("    return 0;\n}\n")
	dir := t.TempDir()
	src := filepath.Join(dir, "c.c")
	if err := os.WriteFile(src, []byte(main.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "c.out")
	if out, err := exec.Command(gccPath, "-std=c2x", "-D_POSIX_C_SOURCE=200809L", "-O0", "-w", "-o", exe, src).CombinedOutput(); err != nil {
		t.Fatalf("gcc: %.800s", out)
	}
	out, err := runBounded(t, exe)
	if err != nil {
		t.Fatalf("gcc program: %v", err)
	}
	results := map[string]int32{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		v, err := strconv.ParseInt(f[1], 10, 32)
		if err != nil {
			continue
		}
		results[f[0]] = int32(v)
	}
	return results, true
}

func TestReturnsTwiceMemoryCorpus(t *testing.T) {
	requireJITHost(t)
	for _, flavor := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(flavor.name, func(t *testing.T) {
			names, precise := runCorpus(t, returnsTwiceCorpus, false, flavor.abi)
			_, blunt := runCorpus(t, returnsTwiceCorpus, true, flavor.abi)
			gcc, haveGCC := gccCorpus(t, returnsTwiceCorpus, names)
			if len(names) < 30 {
				t.Fatalf("only %d corpus cases found", len(names))
			}
			for _, n := range names {
				if precise[n] != blunt[n] {
					t.Errorf("%s: precise %d, blunt %d", n, precise[n], blunt[n])
				}
				if haveGCC && precise[n] != gcc[n] {
					t.Errorf("%s: precise %d, gcc -O0 %d", n, precise[n], gcc[n])
				}
			}
			if !haveGCC {
				t.Log("gcc unavailable: precise and blunt compared only")
			}
		})
	}
}

func TestReturnsTwiceMemoryUnwindCorpus(t *testing.T) {
	requireJITHost(t)
	names, precise := runCorpus(t, returnsTwiceUnwindCorpus, false, abi.C)
	_, blunt := runCorpus(t, returnsTwiceUnwindCorpus, true, abi.C)
	if len(names) < 10 {
		t.Fatalf("only %d unwind cases found", len(names))
	}
	for _, n := range names {
		if precise[n] != blunt[n] {
			t.Errorf("%s: precise %d, blunt %d", n, precise[n], blunt[n])
		}
	}
}

// The analysis result for each function of a source, by object name.
func returnsTwiceMemoryNames(t *testing.T, source string) map[string]map[string]bool {
	t.Helper()
	unit, err := translateIntUnitForTarget(TranslationUnit{Source: source, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}}, "arm64")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]bool{}
	for _, d := range unit.Declarations {
		fn := d.Definition
		if fn == nil {
			continue
		}
		locals, params, blunt := frontend.ReturnsTwiceMemory(fn)
		objects := map[string]bool{}
		for i, l := range fn.Locals {
			objects[l.Name] = blunt || locals[i]
		}
		for i, p := range fn.Params {
			objects[p.Name] = blunt || params[i]
		}
		out[fn.Name] = objects
	}
	return out
}

func TestReturnsTwiceMemoryRule(t *testing.T) {
	const source = `
#include <setjmp.h>
#include <stdunwind.h>
unwind_tag(int) E;
void jump(jmp_buf);
void use(int);
int plain(int a, int b) {              /* nothing changes after the checkpoint */
    jmp_buf jb; int x = a + 1, y = b * 2;
    if (setjmp(jb) == 0) jump(jb);
    return x + y;
}
int changed(int a, int b) {            /* z and b change and are read afterwards */
    jmp_buf jb; int x = a + 1, z = b, dead = 0;
    if (setjmp(jb) == 0) { z += 1; b = 4; dead = 9; jump(jb); }
    return x + z + b;
}
int written_not_read(int a) {
    jmp_buf jb; int w = 0;
    if (setjmp(jb) == 0) { w = a; jump(jb); }
    return a;
}
int result_only(int a) {               /* r receives the call's value: not a write after it */
    jmp_buf jb; int keep = a * 3; int r = setjmp(jb);
    if (r < 3) jump(jb);
    return r + keep;
}
int loop(int n) {                      /* the loop holds the checkpoint */
    jmp_buf jb; int i, s = 0, k = n * 5;
    for (i = 0; i < 3; i++) { if (setjmp(jb) == 0) jump(jb); s += i; }
    return s + k;
}
int before_loop(int n) {               /* a loop before the checkpoint does not count */
    jmp_buf jb; int i, s = 0;
    for (i = 0; i < 3; i++) s += i;
    if (setjmp(jb) == 0) jump(jb);
    return s + i + n;
}
int with_goto(int n) {
    jmp_buf jb; int a = n, b = n * 2;
    if (setjmp(jb) == 0) jump(jb);
    if (a) goto out;
out:
    return a + b;
}
int with_vla(int n) {
    jmp_buf jb; int a = n; int v[n];
    if (setjmp(jb) == 0) jump(jb);
    return a + v[0];
}
int addressed(int n) {
    jmp_buf jb; int a = n, b = n * 2; int *p = &a;
    if (setjmp(jb) == 0) { *p = 3; jump(jb); }
    return a + b;
}
int tried(int n) {
    int a = n, b = n * 2, c = 1;
    try { b += 1; use(a); raise(&E, 1); } catch (&E, int v) { c = v + b; }
    return a + b + c;
}
`
	got := returnsTwiceMemoryNames(t, source)
	for _, tc := range []struct {
		fn     string
		memory []string
		reg    []string
	}{
		{"plain", nil, []string{"a", "b", "x", "y"}},
		{"changed", []string{"z", "b"}, []string{"a", "x", "dead"}},
		{"written_not_read", nil, []string{"a", "w"}},
		{"result_only", nil, []string{"a", "r", "keep"}},
		{"loop", []string{"i", "s"}, []string{"n", "k"}},
		{"before_loop", nil, []string{"n", "s", "i"}},
		{"with_goto", []string{"n", "a", "b"}, nil},
		{"with_vla", []string{"n", "a"}, nil},
		{"tried", []string{"b", "c"}, []string{"n", "a"}},
	} {
		for _, name := range tc.memory {
			if !got[tc.fn][name] {
				t.Errorf("%s: %s should live in memory", tc.fn, name)
			}
		}
		for _, name := range tc.reg {
			if got[tc.fn][name] {
				t.Errorf("%s: %s should stay a register variable", tc.fn, name)
			}
		}
	}
	// Taking the address is the existing rule and not the analysis's.
	if got["addressed"]["b"] {
		t.Errorf("addressed: b should stay a register variable")
	}
}

// TestReturnsTwiceRegistersReused lowers one function under both rules and
// compares the IR: the precise rule keeps the objects that do not change
// after the checkpoint in variables (OpGet and OpSet) and the blunt rule
// moves every one of them to a frame slot.
func TestReturnsTwiceRegistersReused(t *testing.T) {
	const source = `
#include <setjmp.h>
void jump(jmp_buf);
int f(int a, int b, int c) {
    jmp_buf jb; int x = a + 1, y = b * 2, z = c, w = a * 7;
    if (setjmp(jb) == 0) { z += 1; jump(jb); }
    return x + y + z + w;
}`
	count := func(blunt bool) map[string]int {
		unit, err := translateIntUnitForTarget(TranslationUnit{Source: source, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders(), BluntReturnsTwiceMemory: blunt}}, "arm64")
		if err != nil {
			t.Fatal(err)
		}
		targets := map[*frontend.IntFunctionDecl]string{}
		for _, d := range unit.Declarations {
			targets[d] = d.Name
		}
		for _, d := range unit.Declarations {
			if d.Name != "f" {
				continue
			}
			lowered, err := lowerIntFunction(d.Definition, targets, nil, "arm64")
			if err != nil {
				t.Fatal(err)
			}
			histogram := map[string]int{}
			for _, ins := range lowered.program.Instructions() {
				histogram[ins.Op.String()]++
			}
			return histogram
		}
		t.Fatal("f not found")
		return nil
	}
	precise, blunt := count(false), count(true)
	t.Logf("precise: %v", precise)
	t.Logf("blunt:   %v", blunt)
	if blunt["OpGet"]+blunt["OpSet"] != 0 {
		t.Errorf("blunt rule left variables: %v", blunt)
	}
	if precise["OpSet"] < 4 || precise["OpGet"] < 3 {
		t.Errorf("precise rule did not keep the unchanged objects in variables: %v", precise)
	}
	if precise["OpStore32"] >= blunt["OpStore32"] || precise["OpLoad32"] >= blunt["OpLoad32"] || precise["OpStackAddress"] >= blunt["OpStackAddress"] {
		t.Errorf("precise rule did not reduce frame traffic:\nprecise %v\nblunt   %v", precise, blunt)
	}
	// z still goes through the frame: it is stored and loaded in both.
	if precise["OpStore32"] == 0 || precise["OpLoad32"] == 0 {
		t.Errorf("the object changed after the checkpoint left memory: %v", precise)
	}
}

const returnsTwiceBenchSource = `
#include <setjmp.h>
static jmp_buf jb;
static void jump(void) { longjmp(jb, 1); }
/* Work before the checkpoint: the objects are not changed after it. */
long before(long n, long k) {
    long s = 0, t = 1, u = 7;
    for (long i = 0; i < n; i++) { s += i * k + (t ^ u); t = t * 3 + i; u ^= s; }
    if (setjmp(jb) == 0) { if (s == -1) jump(); }
    return s + t + u;
}
/* Work after the checkpoint: the same objects are changed after it. */
long after(long n, long k) {
    long s = 0, t = 1, u = 7;
    if (setjmp(jb) == 0) { if (s == -1) jump(); }
    for (long i = 0; i < n; i++) { s += i * k + (t ^ u); t = t * 3 + i; u ^= s; }
    return s + t + u;
}
/* A short function called often, as a guarded call is. */
long guarded(long a, long b, long c) {
    long x = a * 3 + b, y = b * 5 + c, z = c * 7 + a, w = x ^ y;
    if (setjmp(jb) == 0) { if (a == -1) jump(); }
    return x + y + z + w;
}
long guarded_loop(long n) {
    long sum = 0;
    for (long i = 0; i < n; i++) sum += guarded(i, i + 1, i + 2);
    return sum;
}
`

// BenchmarkReturnsTwiceMemory compares the rules on loops that run before
// and after a checkpoint, and on a short function that holds one.
func BenchmarkReturnsTwiceMemory(b *testing.B) {
	requireJITHost(b)
	for _, rule := range []struct {
		name  string
		blunt bool
	}{{"precise", false}, {"blunt", true}} {
		p := compileReturnsTwice(b, returnsTwiceBenchSource, rule.blunt, abi.C)
		for _, c := range []struct {
			fn   string
			args []uintptr
		}{{"before", []uintptr{2000, 3}}, {"after", []uintptr{2000, 3}}, {"guarded_loop", []uintptr{2000}}} {
			b.Run(c.fn+"/"+rule.name, func(b *testing.B) {
				for i := 0; i < b.N; i++ {
					if _, err := p.Call(c.fn, c.args...); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
