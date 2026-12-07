package nyancc

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/nyanjit/nyancc/frontend/cparse"
)

// Config.Frontend carries every front-end option of the command line into
// the cparse.Config, and parsing with it gives the declarations the
// compiler's own pipeline sees.
func TestConfigFrontend(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "api.h"), []byte("#define API_LEVEL 3\nint api(void);\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "force.h"), []byte("int forced;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, _ := mustParse(t, "-target", "riscv64-linux-gnu", "-std=gnu23", "-ffreestanding", "-DLEVEL=7", "-UNOPE", "-I", dir, "-include", filepath.Join(dir, "force.h"),
		"-fmax-include-depth=9", "-Wno-pragmas", "-funwind-longjmp", "-c", "a.c")
	f := cfg.Frontend()
	if f.Target.Arch() != "riscv64" || f.Standard != cparse.GNU23 || !f.Freestanding || len(f.Macros) != 2 || !f.Macros[1].Undefine ||
		len(f.Include) != 1 || f.Limits.MaxIncludeDepth != 9 || !f.Features.UnwindLongjmp || len(f.Warnings.Options) != 1 {
		t.Fatalf("Frontend() = %+v", f)
	}
	if got, want := f.Target.Internal().GoABIEntryArguments(), abi.MaxArgumentsFor("riscv64"); got != want {
		t.Errorf("go_abi entry limit %d, want %d", got, want)
	}
	f.Time = time.Unix(0, 0)
	u, err := cparse.Parse(context.Background(), "a.c", []byte("#include <api.h>\nint level = LEVEL + API_LEVEL;\nint size = sizeof(long);\n"), f)
	if err != nil {
		t.Fatal(err)
	}
	if u.HasErrors() {
		t.Fatalf("%v", u.Diagnostics)
	}
	for _, name := range []string{"api", "forced", "level", "size"} {
		if _, ok := u.Lookup(name); !ok {
			t.Errorf("%s not declared", name)
		}
	}
	if s, _ := u.Lookup("level"); s.Const == nil || s.Const.Int.Int64() != 10 {
		t.Errorf("level = %+v", s.Const)
	}
	// The zero Config gives the host and C23.
	zero := (&Config{}).Frontend()
	if zero.Target.Arch() == "" || zero.Standard != cparse.C23 || zero.Limits.MaxSourceBytes != DefaultMaxSourceBytes {
		t.Errorf("zero Frontend() = %+v", zero)
	}
}

// The compiler's own parse and the published API agree on what a unit
// declares and how its types are laid out, for each of the two targets whose
// code generation exists.
func TestFrontendAgreesWithPipeline(t *testing.T) {
	src := `
struct P { char c; long x; double d; int b : 5; };
union U { char c; long l; };
int add(int a, int b) { return a + b; }
extern int counter;
static int hidden;
long scale(struct P *p, long k);
`
	for _, arch := range []string{"amd64", "arm64"} {
		cfg := &Config{Arch: arch}
		tu, err := translateIntUnitForTarget(TranslationUnit{Source: src, Options: SourceOptions{Hosted: false}}, arch)
		if err != nil {
			t.Fatal(err)
		}
		u, err := cparse.Parse(context.Background(), "u.c", []byte(src), cfg.Frontend())
		if err != nil || u.HasErrors() {
			t.Fatalf("%s: %v %v", arch, err, u.Diagnostics)
		}
		var internal, public []string
		for _, d := range tu.Declarations {
			internal = append(internal, d.Name)
		}
		for s := range u.Functions() {
			public = append(public, s.Name)
		}
		if strings.Join(internal, " ") != strings.Join(public, " ") {
			t.Errorf("%s: functions %v vs %v", arch, internal, public)
		}
		for name, rec := range tu.FileTags {
			s, ok := u.LookupTag(name)
			if !ok || s.Type.Size() != int64(rec.Bytes) || s.Type.Align() != int64(rec.Alignment) {
				t.Errorf("%s: %s: %v vs %d/%d", arch, name, s.Type, rec.Bytes, rec.Alignment)
			}
			for i, m := range s.Type.Members() {
				if m.Offset != int64(rec.Fields[i].Offset) {
					t.Errorf("%s: %s.%s offset %d vs %d", arch, name, m.Name, m.Offset, rec.Fields[i].Offset)
				}
			}
		}
	}
}

// 386 is parsed and laid out (ILP32) but still refused by the backend.
func TestTarget386FrontendOnly(t *testing.T) {
	cfg := &Config{Arch: "386"}
	u, err := cparse.Parse(context.Background(), "x.c", []byte("struct S { char c; long long x; long double ld; void *p; };\n"), cfg.Frontend())
	if err != nil || u.HasErrors() {
		t.Fatalf("%v %v", err, u.Diagnostics)
	}
	s, _ := u.LookupTag("S")
	if s.Type.Size() != 28 || s.Type.Align() != 4 || s.Type.Members()[3].Offset != 24 {
		t.Errorf("struct S on 386: size %d align %d members %+v", s.Type.Size(), s.Type.Align(), s.Type.Members())
	}
	if _, err := newGoOutputTarget(cfg.TargetSpec()); err == nil || !strings.Contains(err.Error(), "not yet supported on 386") {
		t.Errorf("Go assembly must still reject 386: %v", err)
	}
	if got := frontendTarget("386"); !got.ILP32() || got.GoABICallArguments() != abi.MaxGoCallArgumentsFor("386") {
		t.Errorf("frontendTarget(386) = %+v", got)
	}
}
