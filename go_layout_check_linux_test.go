package nyancc

// Layout reconciliation between C and Go (docs/STUDY-go-abi.md A.4 rule 7):
// generated Go types and hand-written Go types are checked against the C
// record layout by Go compile-time assertions. The Go builds run with every
// installed Go 1.26/1.27 toolchain and GOARCH=arm64, amd64 and 386 (type check
// only; the generators support arm64 and amd64, so 386 exists to show that
// the assertions fire where int64 alignment differs).

import (
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// goToolchains maps "1.26" and "1.27" to a go binary. NYANCC_GO_TOOLCHAINS may
// list GOROOT directories (colon separated); otherwise the running toolchain,
// mise installs and the module cache's downloaded toolchains are searched.
func goToolchains(t *testing.T) map[string]string {
	t.Helper()
	var roots []string
	if env := os.Getenv("NYANCC_GO_TOOLCHAINS"); env != "" {
		roots = strings.Split(env, ":")
	} else {
		roots = append(roots, runtime.GOROOT())
		home, _ := os.UserHomeDir()
		for _, pattern := range []string{
			filepath.Join(home, ".local/share/mise/installs/go/*"),
			filepath.Join(home, "go/pkg/mod/golang.org/toolchain@*"),
		} {
			matches, _ := filepath.Glob(pattern)
			roots = append(roots, matches...)
		}
	}
	found := make(map[string]string)
	for _, root := range roots {
		bin := filepath.Join(root, "bin", "go")
		probe := exec.Command(bin, "env", "GOVERSION")
		probe.Dir = os.TempDir()
		probe.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GOROOT=")
		out, err := probe.Output()
		if err != nil {
			continue
		}
		version := strings.TrimPrefix(strings.TrimSpace(string(out)), "go")
		parts := strings.SplitN(version, ".", 3)
		if len(parts) < 2 || parts[0] != "1" || parts[1] < "26" {
			continue
		}
		minor := parts[0] + "." + parts[1]
		if found[minor] == "" {
			found[minor] = bin
		}
	}
	if len(found) == 0 {
		t.Skip("no Go 1.26 or later toolchain found")
	}
	return found
}

func runGoTool(bin, dir, goarch string, args ...string) (string, error) {
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	env := make([]string, 0, len(os.Environ())+6)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GOROOT=") && !strings.HasPrefix(kv, "GOARCH=") && !strings.HasPrefix(kv, "GOFLAGS=") {
			env = append(env, kv)
		}
	}
	env = append(env, "GOWORK=off", "GOTOOLCHAIN=local", "CGO_ENABLED=0", "GOARCH="+goarch, "GOOS=linux", "GOFLAGS=-mod=mod", "GOPROXY=off")
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func writeLayoutModule(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	sums, err := os.ReadFile("go.sum")
	if err != nil {
		t.Fatal(err)
	}
	files["go.mod"] = "module fixture\n\ngo 1.26.0\n\nrequire github.com/ebitengine/purego v0.12.0-alpha.2\n"
	files["go.sum"] = string(sums)
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// layoutArchitectures are the generator targets paired with GOARCH.
var layoutArchitectures = []string{"arm64", "amd64"}

// A broad set of record shapes in extern "Go" signatures. Everything here is
// accepted by the generators; the layout assertions are part of the output.
const goLayoutShapes = `
#include <stdint.h>
#include <stddef.h>
#include <uchar.h>
#include <stdbool.h>
enum E8 : unsigned char { A8, B8 };
enum E32 { X32, Y32 };
struct inner { char x; int y; };
struct ordinary { char c; _Bool b; short s; long l; void *p; float f; double d; int a[3]; struct inner n; };
struct nested { struct inner a; struct inner b[2]; struct ordinary o; };
struct chars { char16_t a; char32_t b; wchar_t w; bool z; enum E8 e8; enum E32 e32; };
struct wide { long double ld; char c; };
struct cplx { char c; double _Complex d; float _Complex f; };
struct bits { _BitInt(24) a; _BitInt(7) b; unsigned _BitInt(64) c; char t; };
union u { int i; double d; char c[5]; };
struct withunion { char c; union u v; };
struct bf { int a : 3; int b : 5; char c; };
struct anon { char c; union { int i; float f; }; };
struct al8 { char c; _Alignas(8) char d; };
extern "Go" struct ordinary F1(struct ordinary v) { return v; }
extern "Go" struct chars F2(struct chars v) { return v; }
extern "Go" struct wide F3(struct wide v) { return v; }
extern "Go" struct cplx F4(struct cplx v) { return v; }
extern "Go" struct bits F5(struct bits v) { return v; }
extern "Go" struct withunion F6(struct withunion v) { return v; }
extern "Go" struct bf F7(struct bf v) { return v; }
extern "Go" struct anon F8(struct anon v) { return v; }
extern "Go" struct al8 F9(struct al8 v) { return v; }
extern "Go" struct nested F10(struct nested v) { return v; }
`

func TestGoLayoutGeneratedTypesBuild(t *testing.T) {
	skipOnILP32Host(t)
	toolchains := goToolchains(t)
	for _, arch := range layoutArchitectures {
		t.Run(arch, func(t *testing.T) {
			unit := TranslationUnit{Source: goLayoutShapes, Options: SourceOptions{IncludeFS: StandardHeaders()}}
			decl, asm, err := EmitGoAssemblyPackage(unit, compile.TargetSpec{Architecture: arch}, "shapes", nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"Unsafe.Sizeof(NyanccStruct1{})", "Unsafe.Alignof(NyanccStruct1{})", "Unsafe.Offsetof(NyanccStruct1{}.N)"} {
				if !strings.Contains(decl, want) {
					t.Fatalf("generated Go lacks %q", want)
				}
			}
			dir := writeLayoutModule(t, map[string]string{"shapes/entry.go": decl, "shapes/entry.s": asm})
			for version, bin := range toolchains {
				for _, command := range [][]string{{"build", "./..."}, {"vet", "./..."}} {
					if out, err := runGoTool(bin, dir, arch, command...); err != nil {
						t.Errorf("go %s %s GOARCH=%s: %v\n%s", version, command[0], arch, err, out)
					}
				}
			}
		})
	}
}

// A generated type that disagrees with the layout fails go build: change one
// generated offset assertion and confirm that the Go compiler names it.
func TestGoLayoutGeneratedAssertionFires(t *testing.T) {
	skipOnILP32Host(t)
	toolchains := goToolchains(t)
	unit := TranslationUnit{Source: goLayoutShapes, Options: SourceOptions{IncludeFS: StandardHeaders()}}
	decl, asm, err := EmitGoAssemblyPackage(unit, compile.TargetSpec{}, "shapes", nil)
	if err != nil {
		t.Fatal(err)
	}
	// Swap two fields of the generated ordinary struct.
	broken := strings.Replace(decl, "\tS int16\n\tL int64\n", "\tL int64\n\tS int16\n", 1)
	if broken == decl {
		t.Fatal("generated struct layout changed; update the test")
	}
	dir := writeLayoutModule(t, map[string]string{"shapes/entry.go": broken, "shapes/entry.s": asm})
	for version, bin := range toolchains {
		out, err := runGoTool(bin, dir, runtime.GOARCH, "build", "./...")
		if err == nil || !strings.Contains(out, "NyanccStruct1{}") || !strings.Contains(out, "invalid array length") {
			t.Errorf("go %s: broken generated type was accepted or unnamed: %v\n%s", version, err, out)
		}
	}
}

const handWrittenLayoutC = `
#include <stddef.h>
struct pt { int x; long y; };
struct rec { char c; struct pt p; short s[3]; void *q; double d; };
union un { int i; double d; };
struct bf { int a : 3; char c; };
struct flex { int n; char tail[]; };
struct al8 { char c; _Alignas(8) char d; };
struct ldd { char c; long double v; };
#pragma pack(push, 1)
struct packed { char c; int i; };
#pragma pack(pop)
`

const handWrittenGo = `
type Pt struct {
	X int32
	_ [4]byte
	Y int64
}
type Rec struct {
	C int8
	_ [7]byte
	P Pt
	S [3]int16
	_ [2]byte
	Q uintptr
	D float64
}
type Un [8]byte
type Bf struct {
	A [1]byte
	C int8
	_ [2]byte
}
type Flex struct{ N int32 }
type Al8 struct {
	_ [0]uint64
	C int8
	_ [7]byte
	D int8
	_ [7]byte
}
type Ldd struct {
	C int8
	_ [15]byte
	V [16]byte
}
type Packed struct {
	C int8
	I [4]byte
}
`

var handWrittenChecks = []GoLayoutCheck{
	{CType: "struct pt", GoType: "Pt"},
	{CType: "struct rec", GoType: "Rec"},
	{CType: "union un", GoType: "Un"},
	{CType: "struct bf", GoType: "Bf", Fields: map[string]string{"c": "C"}},
	{CType: "struct flex", GoType: "Flex"},
	{CType: "struct al8", GoType: "Al8"},
	{CType: "struct ldd", GoType: "Ldd"},
	{CType: "struct packed", GoType: "Packed", Fields: map[string]string{"c": "C", "i": "I"}},
}

func emitHandWrittenCheck(t *testing.T, arch string, checks []GoLayoutCheck) (goSource, cSkeleton string) {
	t.Helper()
	unit := TranslationUnit{Source: handWrittenLayoutC, Options: SourceOptions{IncludeFS: StandardHeaders()}}
	goSource, cSkeleton, err := EmitGoLayoutCheck([]TranslationUnit{unit}, compile.TargetSpec{Architecture: arch}, "fixture", checks)
	if err != nil {
		t.Fatal(err)
	}
	return goSource, cSkeleton
}

func TestGoLayoutHandWrittenBuilds(t *testing.T) {
	skipOnILP32Host(t)
	toolchains := goToolchains(t)
	for _, arch := range layoutArchitectures {
		t.Run(arch, func(t *testing.T) {
			check, skeleton := emitHandWrittenCheck(t, arch, handWrittenChecks)
			if !strings.Contains(skeleton, "_Static_assert(offsetof(struct rec, q) == 32,") {
				t.Fatalf("unexpected C skeleton:\n%s", skeleton)
			}
			dir := writeLayoutModule(t, map[string]string{"types.go": "package fixture\n" + handWrittenGo, "layout.go": check})
			for version, bin := range toolchains {
				for _, command := range [][]string{{"build", "."}, {"vet", "."}} {
					if out, err := runGoTool(bin, dir, arch, command...); err != nil {
						t.Errorf("go %s %s GOARCH=%s: %v\n%s", version, command[0], arch, err, out)
					}
				}
			}
		})
	}
}

// The C skeleton must hold for the C records themselves: gcc evaluates the
// _Static_assert declarations against its own layout (the compiler of the
// platform's C ABI).
func TestGoLayoutHandWrittenSkeletonMatchesGCC(t *testing.T) {
	gcc, err := exec.LookPath("gcc")
	if err != nil {
		t.Skip("gcc not available")
	}
	arch := runtime.GOARCH
	if arch != "arm64" && arch != "amd64" {
		t.Skip("host is not arm64 or amd64")
	}
	_, skeleton := emitHandWrittenCheck(t, arch, handWrittenChecks)
	path := filepath.Join(t.TempDir(), "layout.c")
	if err := os.WriteFile(path, []byte(handWrittenLayoutC+skeleton), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(gcc, "-std=c2x", "-fsyntax-only", path).CombinedOutput(); err != nil {
		t.Fatalf("gcc rejects the skeleton: %v\n%s", err, out)
	}
	// ... and nyancc itself accepts the same assertions.
	unit := TranslationUnit{Source: handWrittenLayoutC + skeleton, Options: SourceOptions{IncludeFS: StandardHeaders()}}
	if _, err := translateIntUnitForTarget(unit, arch); err != nil {
		t.Fatalf("nyancc rejects the skeleton: %v", err)
	}
}

func TestGoLayoutHandWrittenNegative(t *testing.T) {
	skipOnILP32Host(t)
	toolchains := goToolchains(t)
	const arch = "amd64"
	cases := []struct {
		name, goTypes string
		checks        []GoLayoutCheck
		goarch        string
		want          []string
	}{
		{"wrong-field-order", "type Pt struct {\n\tY int64\n\tX int32\n\t_ [4]byte\n}", []GoLayoutCheck{{CType: "struct pt", GoType: "Pt"}},
			arch, []string{"Offsetof(Pt{}.X)", "Offsetof(Pt{}.Y)"}},
		{"missing-padding", "type Al8 struct {\n\t_ [0]uint64\n\tC int8\n\tD int8\n}", []GoLayoutCheck{{CType: "struct al8", GoType: "Al8"}},
			arch, []string{"Al8{}"}},
		{"int-for-int64", "type Pt struct {\n\tX int32\n\t_ [4]byte\n\tY int32\n\t_ [4]byte\n}", []GoLayoutCheck{{CType: "struct pt", GoType: "Pt"}},
			arch, []string{"Alignof(Pt{})"}},
		{"trailing-zero-size", "type Flex struct {\n\tN int32\n\tTail [0]int32\n}", []GoLayoutCheck{{CType: "struct flex", GoType: "Flex"}},
			arch, []string{"Sizeof(Flex{})"}},
		{"trailing-empty-struct", "type Flex struct {\n\tN int32\n\t_ struct{}\n}", []GoLayoutCheck{{CType: "struct flex", GoType: "Flex"}},
			arch, []string{"Sizeof(Flex{})"}},
		{"alignment-lost", "type Al8 struct {\n\tC int8\n\t_ [7]byte\n\tD int8\n\t_ [7]byte\n}", []GoLayoutCheck{{CType: "struct al8", GoType: "Al8"}},
			arch, []string{"Alignof(Al8{})"}},
		{"carrier-too-small", "type Un [4]byte", []GoLayoutCheck{{CType: "union un", GoType: "Un"}},
			arch, []string{"Sizeof(Un{})"}},
		{"packed-as-natural-struct", "type Packed struct {\n\tC int8\n\tI int32\n}", []GoLayoutCheck{{CType: "struct packed", GoType: "Packed", Fields: map[string]string{"c": "C", "i": "I"}}},
			arch, []string{"Sizeof(Packed{})", "Offsetof(Packed{}.I)"}},
		// On 386 an int is 4 bytes and int64 is 4-aligned: numbers computed for
		// amd64 do not hold, so the assertions are expected to fire there.
		{"int-for-long-on-386", "type Pt struct {\n\tX int32\n\t_ [4]byte\n\tY int\n}", []GoLayoutCheck{{CType: "struct pt", GoType: "Pt"}},
			"386", []string{"Sizeof(Pt{})"}},
		{"int64-alignment-on-386", "type Pt struct {\n\tX int32\n\t_ [4]byte\n\tY int64\n}", []GoLayoutCheck{{CType: "struct pt", GoType: "Pt"}},
			"386", []string{"Alignof(Pt{})"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			check, _ := emitHandWrittenCheck(t, arch, tc.checks)
			// The numbers are the amd64 target's; build constraint dropped so
			// that the 386 cases compile the same file.
			check = strings.Replace(check, "//go:build linux && "+arch+"\n", "", 1)
			dir := writeLayoutModule(t, map[string]string{"types.go": "package fixture\n" + tc.goTypes, "layout.go": check})
			for version, bin := range toolchains {
				out, err := runGoTool(bin, dir, tc.goarch, "build", ".")
				if err == nil {
					t.Errorf("go %s GOARCH=%s: wrong Go type accepted", version, tc.goarch)
					continue
				}
				if !strings.Contains(out, "invalid array length") {
					t.Errorf("go %s: unexpected failure\n%s", version, out)
				}
				for _, want := range tc.want {
					if !strings.Contains(out, want) {
						t.Errorf("go %s: error does not name %q\n%s", version, want, out)
					}
				}
			}
			if tc.goarch == "386" {
				// go vet reports the same type error.
				for version, bin := range toolchains {
					if out, err := runGoTool(bin, dir, "386", "vet", "."); err == nil {
						t.Errorf("go %s vet GOARCH=386 accepted the type\n%s", version, out)
					}
				}
			}
		})
	}
}

func TestGoLayoutCheckErrors(t *testing.T) {
	skipOnILP32Host(t)
	unit := TranslationUnit{Source: handWrittenLayoutC, Options: SourceOptions{IncludeFS: StandardHeaders()}}
	for _, tc := range []struct {
		name   string
		checks []GoLayoutCheck
		want   string
	}{
		{"unknown-record", []GoLayoutCheck{{CType: "struct nothing", GoType: "T"}}, `no complete record "struct nothing"`},
		{"wrong-kind", []GoLayoutCheck{{CType: "struct un", GoType: "T"}}, "no complete record"},
		{"bad-go-name", []GoLayoutCheck{{CType: "struct pt", GoType: "not valid"}}, "invalid Go type name"},
		{"unknown-member", []GoLayoutCheck{{CType: "struct pt", GoType: "T", Fields: map[string]string{"zz": "Z"}}}, `has no member "zz"`},
		{"duplicate", []GoLayoutCheck{{CType: "struct pt", GoType: "T"}, {CType: "struct rec", GoType: "T"}}, "duplicate Go type"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := EmitGoLayoutCheck([]TranslationUnit{unit}, compile.TargetSpec{}, "p", tc.checks)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v, want %q", err, tc.want)
			}
		})
	}
}

// Diagnostics for records the Go side cannot represent faithfully.
func TestGoBindingRejectsUnrepresentableRecords(t *testing.T) {
	skipOnILP32Host(t)
	for _, tc := range []struct{ name, source, want string }{
		{"packed", "#pragma pack(1)\nstruct pk { char c; int i; };\nextern \"Go\" int G(struct pk v) { return v.i; }\n",
			`member "i" of struct pk is at offset 1`},
		{"flexible", "struct fx { int n; char tail[]; };\nextern \"Go\" int G(struct fx v) { return v.n; }\n",
			"flexible array member"},
		{"packed-result", "#pragma pack(1)\nstruct pk { char c; long l; };\nextern \"Go\" struct pk G(void) { struct pk v = {1, 2}; return v; }\n",
			`member "l" of struct pk is at offset 1`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := EmitGoAssemblyPackage(TranslationUnit{Source: tc.source}, compile.TargetSpec{}, "p", nil)
			if err == nil || !strings.Contains(err.Error(), "Go binding for G cannot") || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v, want a Go binding diagnostic containing %q", err, tc.want)
			}
		})
	}
}

// Random record shapes (the fuzz_layout_test.go generator): gcc must accept
// the _Static_assert skeleton nyancc derives from its own layout, and every
// generated Go carrier must build.
func TestGoLayoutRandomRecordsMatchGCC(t *testing.T) {
	requireJITHost(t)
	gcc, err := exec.LookPath("gcc")
	if err != nil {
		t.Skip("gcc not available")
	}
	arch := runtime.GOARCH
	if arch != "arm64" && arch != "amd64" {
		t.Skip("host is not arm64 or amd64")
	}
	toolchains := goToolchains(t)
	var gobin string
	for _, bin := range toolchains {
		gobin = bin
		break
	}
	n := fuzzCount(40)
	base := fuzzSeedBase()
	records, generated := 0, 0
	for seed := base; seed < base+int64(n); seed++ {
		g := &flGen{r: rand.New(rand.NewSource(seed + 770000))}
		var defs strings.Builder
		defs.WriteString("#include <stddef.h>\n#include <stdbool.h>\n#include <stdalign.h>\nenum FS : short { FS_A, FS_B };\nenum FU : unsigned char { FU_A, FU_B };\n")
		g.newRec(2, g.pick(4) == 0, false)
		g.newRec(2, g.pick(4) == 0, false)
		for _, r := range g.recs {
			pack := 0
			if g.pick(4) == 0 {
				pack = []int{1, 2, 4, 8}[g.pick(4)]
				fmt.Fprintf(&defs, "#pragma pack(push, %d)\n", pack)
			}
			r.def(&defs, "", true)
			defs.WriteString(";\n")
			if pack != 0 {
				defs.WriteString("#pragma pack(pop)\n")
			}
		}
		var checks []GoLayoutCheck
		for _, r := range g.recs {
			kw := "struct "
			if r.union {
				kw = "union "
			}
			check := GoLayoutCheck{CType: kw + r.name, GoType: "T" + r.name, Fields: map[string]string{}}
			for _, m := range r.mem {
				if m.anon == nil && m.name != "" && m.bits < 0 {
					check.Fields[m.name] = goAggregateFieldName(m.name)
				}
			}
			checks = append(checks, check)
		}
		unit := TranslationUnit{Source: defs.String(), Options: SourceOptions{IncludeFS: StandardHeaders()}}
		_, skeleton, err := EmitGoLayoutCheck([]TranslationUnit{unit}, compile.TargetSpec{Architecture: arch}, "p", checks)
		if err != nil {
			t.Logf("seed %d: nyancc does not accept the shape: %v", seed, err)
			continue
		}
		records += len(checks)
		path := filepath.Join(t.TempDir(), "r.c")
		if err := os.WriteFile(path, []byte(defs.String()+skeleton), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(gcc, "-std=c2x", "-fsyntax-only", path).CombinedOutput(); err != nil {
			t.Errorf("seed %d: nyancc layout differs from gcc: %v\n%s\n%s", seed, err, out, defs.String())
		}
		// Generated Go carriers for the same records.
		parsed, err := translateIntUnitForTarget(unit, arch)
		if err != nil {
			t.Fatal(err)
		}
		aggregates := newSysoAggregateTypes(arch)
		var tags []string
		for tag := range parsed.FileTags {
			tags = append(tags, tag)
		}
		sort.Strings(tags)
		for _, tag := range tags {
			rec := parsed.FileTags[tag]
			if rec.Enum != nil || !rec.Complete || aggregates.goMemoryType(frontend.RecordType(rec)) == "" {
				continue
			}
			generated++
		}
		if len(aggregates.decls) == 0 {
			continue
		}
		src := "package p\n\nimport \"unsafe\"\n\nvar _ = unsafe.Sizeof(0)\n" + aggregates.declarations()
		dir := writeLayoutModule(t, map[string]string{"p.go": src})
		if out, err := runGoTool(gobin, dir, arch, "vet", "."); err != nil {
			t.Errorf("seed %d: generated Go types do not build: %v\n%s\n%s\n%s", seed, err, out, defs.String(), src)
		}
	}
	t.Logf("%d records checked against gcc, %d accepted by the Go carrier generator", records, generated)
}
