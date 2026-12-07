//go:build linux && (amd64 || arm64)

package nyancc

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/moriyoshi/nyanjit/compile"
)

func TestOpaqueRecordBindingRoundTrip(t *testing.T) {
	const source = `
union mixed { double floating; long integer; };
union fp { double first; double second; };
union large { unsigned char bytes[24]; double aligned; };
struct flags {
 unsigned int a : 20;
 signed int b : 12;
 unsigned int c : 12;
 signed int d : 12;
};
struct nested { char prefix; union mixed value; struct flags flags; long suffix; };

extern "Go" union mixed MixedMake(void) { union mixed v; v.floating = 3.25; return v; }
extern "Go" int MixedCheck(union mixed v) { return v.floating == 3.25; }
extern "Go" union mixed MixedChange(union mixed v) { v.integer = 1234567; return v; }
extern "Go" int MixedInteger(union mixed v) { return v.integer == 1234567; }
extern "Go" union fp FloatMake(void) { union fp v; v.first = 6.5; return v; }
extern "Go" int FloatCheck(union fp v) { return v.second == 6.5; }
extern "Go" union large LargeMake(void) {
 union large v; int i; for (i = 0; i < 24; i++) v.bytes[i] = i + 1; return v;
}
extern "Go" union large LargeChange(union large v) {
 int i; for (i = 0; i < 24; i++) v.bytes[i] += 3; return v;
}
extern "Go" int LargeCheck(union large v) {
 int i; for (i = 0; i < 24; i++) if (v.bytes[i] != i + 4) return 0; return 1;
}
extern "Go" struct flags FlagsMake(void) {
 struct flags v; v.a = 900001; v.b = -1234; v.c = 3001; v.d = -1000; return v;
}
extern "Go" int FlagsCheck(struct flags v) {
 return v.a == 900001 && v.b == -1234 && v.c == 3001 && v.d == -1000;
}
extern "Go" struct flags FlagsChange(struct flags v) {
 v.a -= 100; v.b += 100; v.c += 10; v.d -= 20; return v;
}
extern "Go" int FlagsChanged(struct flags v) {
 return v.a == 899901 && v.b == -1134 && v.c == 3011 && v.d == -1020;
}
extern "Go" int MixedArgs(int a, double b, union mixed m, int c, struct flags f, double d, union fp p, union large l, int z) {
 return a == 7 && b == 1.5 && m.floating == 3.25 && c == 9 &&
        f.a == 900001 && f.b == -1234 && f.c == 3001 && f.d == -1000 &&
        d == 2.5 && p.first == 6.5 && l.bytes[0] == 1 && l.bytes[23] == 24 && z == 11;
}
extern "Go" struct nested NestedMake(void) {
 struct nested n; n.prefix = 17; n.value.floating = 3.25;
 n.flags.a = 900001; n.flags.b = -1234; n.flags.c = 3001; n.flags.d = -1000;
 n.suffix = 56789; return n;
}
extern "Go" int NestedCheck(struct nested n) {
 return n.prefix == 17 && n.value.floating == 3.25 && n.flags.a == 900001 &&
 n.flags.b == -1234 && n.flags.c == 3001 && n.flags.d == -1000 && n.suffix == 56789;
}
extern "Go" struct nested NestedChange(struct nested n) {
 n.prefix += 2; n.value.integer = 1234567; n.flags.b += 100; n.suffix += 5; return n;
}
extern "Go" int NestedChanged(struct nested n) {
 return n.prefix == 19 && n.value.integer == 1234567 && n.flags.a == 900001 &&
 n.flags.b == -1134 && n.flags.c == 3001 && n.flags.d == -1000 && n.suffix == 56794;
}
struct anonymous_record { int tag; union { double floating; long integer; }; int tail; };
extern "Go" struct anonymous_record ZAnonymousMake(void) {
 struct anonymous_record v; v.tag = 4; v.floating = 9.5; v.tail = 7; return v;
}
extern "Go" int ZAnonymousCheck(struct anonymous_record v) {
 return v.tag == 4 && v.floating == 9.5 && v.tail == 7;
}
extern "Go" struct anonymous_record ZAnonymousChange(struct anonymous_record v) {
 v.tag += 1; v.integer = 12345; v.tail += 2; return v;
}
extern "Go" int ZAnonymousChanged(struct anonymous_record v) {
 return v.tag == 5 && v.integer == 12345 && v.tail == 9;
}
`
	const caller = `package main
import "fixture/native"
func main() {
 m := native.MixedMake()
 if len(m) != 8 || native.MixedCheck(m) != 1 { panic("mixed union return or argument") }
 m2 := native.MixedChange(m)
 if native.MixedInteger(m2) != 1 { panic("mixed union update") }
 f := native.FloatMake()
 if len(f) != 8 || native.FloatCheck(f) != 1 { panic("floating union") }
 l := native.LargeMake()
 if len(l) != 24 { panic("large union size") }
 for i, b := range l { if b != byte(i + 1) { panic("large union bytes") } }
 l2 := native.LargeChange(l)
 if native.LargeCheck(l2) != 1 { panic("large union update") }
 for i, b := range l2 { if b != byte(i + 4) { panic("large union updated bytes") } }
 flags := native.FlagsMake()
 if native.FlagsCheck(flags) != 1 || native.FlagsChanged(native.FlagsChange(flags)) != 1 { panic("bitfields") }
 if native.MixedArgs(7, 1.5, m, 9, flags, 2.5, f, l, 11) != 1 { panic("mixed argument classes") }
 n := native.NestedMake()
 if n.Prefix != 17 || n.Suffix != 56789 || native.NestedCheck(n) != 1 { panic("nested return or layout") }
 n.Value = m2
 if native.MixedInteger(n.Value) != 1 { panic("nested union field") }
 n = native.NestedChange(native.NestedMake())
 if n.Prefix != 19 || n.Suffix != 56794 || native.NestedChanged(n) != 1 { panic("nested update") }
 a := native.ZAnonymousMake()
 if len(a) != 24 || native.ZAnonymousCheck(a) != 1 || native.ZAnonymousChanged(native.ZAnonymousChange(a)) != 1 { panic("anonymous union") }
}
`
	for _, kind := range []string{"syso", "assembly"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			native := filepath.Join(dir, "native")
			if kind == "syso" {
				if err := EmitSysoPackage(t.Context(), TranslationUnit{Source: source}, compile.TargetSpec{}, SysoOptions{Output: native, Package: "native", Sysroot: sysoTestSysroot(t)}); err != nil {
					t.Fatal(err)
				}
			} else {
				decl, asm, err := EmitGoAssemblyPackage(TranslationUnit{Source: source}, compile.TargetSpec{}, "native", nil)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(native, 0700); err != nil {
					t.Fatal(err)
				}
				for name, content := range map[string]string{"entries.go": decl, "entries_" + runtime.GOARCH + ".s": asm} {
					if err := os.WriteFile(filepath.Join(native, name), []byte(content), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			sums, err := os.ReadFile("go.sum")
			if err != nil {
				t.Fatal(err)
			}
			for name, content := range map[string]string{"go.mod": "module fixture\n\ngo 1.26.0\n\nrequire github.com/ebitengine/purego v0.12.0-alpha.2\n", "go.sum": string(sums), "main.go": caller} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "run", "-mod=mod", ".")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOARCH="+runtime.GOARCH)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("run opaque record bindings: %v\n%s", err, output)
			}
		})
	}
}
