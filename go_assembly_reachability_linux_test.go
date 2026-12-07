//go:build linux && (amd64 || arm64)

package nyancc

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/compile"
)

func TestGoAssemblySelectedReachability(t *testing.T) {
	const source = `
extern int unavailable(void);
int unused(void) { return unavailable(); }
struct pair { long first, second; };
static _Atomic(struct pair) unused_cell;
long unused_atomic(void) { struct pair copy = unused_cell; return copy.first; }
static int (*unused_callback)(void) = unavailable;
static int recurse(int n) { return n ? 1 + recurse(n - 1) : 0; }
static int (*callback)(int) = recurse;
extern "Go" int Count(int n) { return callback(n); }
`
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			decl, asm, err := EmitGoAssemblyPackage(TranslationUnit{Source: source}, compile.TargetSpec{Architecture: arch}, "main", nil)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(decl, atomicLibraryName) {
				t.Fatal("unused atomic function introduced a runtime dependency")
			}
			sums, err := os.ReadFile("go.sum")
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			for name, content := range map[string]string{
				"go.mod": "module fixture\n\ngo 1.26.0\n\nrequire github.com/ebitengine/purego v0.12.0-alpha.2\n",
				"go.sum": string(sums), "entry.go": decl, "entry.s": asm,
				"main.go": "package main\nfunc main() { if Count(10) != 10 { panic(\"recursion or function pointer\") } }\n",
			} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			action := "build"
			if arch == runtime.GOARCH {
				action = "run"
			}
			cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), action, "-mod=mod", ".")
			cmd.Dir, cmd.Env = dir, append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOARCH="+arch)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("go %s: %v\n%s", action, err, output)
			}
		})
	}
}

func TestGoAssemblyLeafReachableData(t *testing.T) {
	const source = `
extern long unavailable;
static long *unused = &unavailable;
thread_local long scratch;
alignas(64) static long aligned;
struct Node { struct Node *next; long value; };
static struct Node second;
static struct Node first = { &second, 19 };
static struct Node second = { &first, 23 };
extern "Go" long Entry(void) { return first.value + first.next->value; }
`
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			decl, asm, err := EmitGoAssemblyPackage(TranslationUnit{Source: source}, compile.TargetSpec{Architecture: arch}, "fixture", nil)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(decl, "purego") {
				t.Fatalf("leaf entry used a native binding: %s", decl)
			}
			if got := strings.Count(asm, "GLOBL nyancc_data_"); got != 2 {
				t.Fatalf("emitted %d data objects, want the two linked nodes", got)
			}
		})
	}
}

func TestGoAssemblySelectedUnresolvedDiagnostic(t *testing.T) {
	for _, tc := range []struct {
		source, symbol string
		hosted         bool
	}{
		{`extern int unavailable(void); extern "Go" int Entry(void) { return unavailable(); }`, "unavailable", false},
		{`extern int unavailable(void); extern "Go" int Entry(void) { return unavailable(); }`, "unavailable", true},
		{`extern int abs(unsigned int); extern "Go" int Entry(void) { return abs(1); }`, "abs", true},
		{`extern int abs(int); extern "Go" int Entry(void) { return abs(-1); }`, "abs", false},
	} {
		unit := TranslationUnit{Source: tc.source + "\n", Options: SourceOptions{Hosted: tc.hosted}}
		_, _, err := EmitGoAssemblyPackage(unit, compile.TargetSpec{Architecture: "amd64"}, "fixture", nil)
		if err == nil || !strings.Contains(err.Error(), `cannot resolve symbol "`+tc.symbol+`"`) {
			t.Errorf("hosted=%t, source %q: got %v, want unresolved %s", tc.hosted, tc.source, err, tc.symbol)
		}
	}
}
