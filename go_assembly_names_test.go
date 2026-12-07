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

func TestGoAssemblyRejectsShadowedSignatureTypes(t *testing.T) {
	skipOnILP32Host(t)
	tests := []struct {
		source  string
		exports map[string]string
		shadow  string
	}{
		{"int f(int x) { return x; }", map[string]string{"f": "int32"}, "int32"},
		{"void f(void) {} double g(double x) { return x; }", map[string]string{"f": "float64", "g": "G"}, "float64"},
		{"void *f(void *x) { return x; }", map[string]string{"f": "uintptr"}, "uintptr"},
	}
	for _, tt := range tests {
		_, _, err := EmitGoAssemblyPackage(TranslationUnit{Source: tt.source + "\n"}, compile.TargetSpec{}, "p", tt.exports)
		if err == nil || !strings.Contains(err.Error(), tt.shadow) {
			t.Errorf("shadow %s: expected descriptive error, got %v", tt.shadow, err)
		}
	}
	if _, _, err := EmitGoAssemblyPackage(TranslationUnit{Source: "long f(long x) { return x; }\n"}, compile.TargetSpec{}, "p", map[string]string{"f": "int32"}); err != nil {
		t.Fatalf("unused predeclared type name should be allowed: %v", err)
	}
}

func TestGoAssemblyRejectsShadowedWrapperBuiltins(t *testing.T) {
	skipOnILP32Host(t)
	for _, name := range []string{"len", "any", "uintptr", "complex128"} {
		t.Run(name, func(t *testing.T) {
			_, _, err := EmitGoAssemblyPackage(TranslationUnit{Source: "int f(int x, ...) { return x; }\n"}, compile.TargetSpec{}, "p", map[string]string{"f": name})
			if err == nil || !strings.Contains(err.Error(), name) {
				t.Fatalf("expected error identifying shadowed %s, got %v", name, err)
			}
		})
	}
	_, _, err := EmitGoAssemblyPackage(TranslationUnit{Source: "int f(int x, ...) { return x; } void g(void) {}\n"}, compile.TargetSpec{}, "p", map[string]string{"f": "F", "g": "len"})
	if err == nil || !strings.Contains(err.Error(), "len") {
		t.Fatalf("expected cross-entry wrapper collision, got %v", err)
	}
	for _, tc := range []struct{ source, name string }{
		{"int f(int x) { return x; }\n", "len"},
		{"int f(int x) { if (x) return f(x-1); return 0; }\n", "len"},
		{"int f(int x, ...) { return x; }\n", "recover"},
	} {
		if _, _, err := EmitGoAssemblyPackage(TranslationUnit{Source: tc.source}, compile.TargetSpec{}, "p", map[string]string{"f": tc.name}); err != nil {
			t.Errorf("unused name %s rejected: %v", tc.name, err)
		}
	}
}

func TestGoAssemblyMainSignature(t *testing.T) {
	skipOnILP32Host(t)
	_, _, err := EmitGoAssemblyPackage(TranslationUnit{Source: "extern \"Go\" int main(void) { return 5; }\n"}, compile.TargetSpec{}, "main", nil)
	if err == nil || !strings.Contains(err.Error(), "main function must have no parameters or results") {
		t.Fatalf("marked C main: expected main signature error, got %v", err)
	}
	for _, source := range []string{
		"int f(void) { return 5; }",
		"void f(int n) {}",
		"void f(int n, ...) {}",
	} {
		_, _, err := EmitGoAssemblyPackage(TranslationUnit{Source: source + "\n"}, compile.TargetSpec{}, "main", map[string]string{"f": "main"})
		if err == nil || !strings.Contains(err.Error(), "main function must have no parameters or results") {
			t.Errorf("%s: expected main signature error, got %v", source, err)
		}
		if _, _, err := EmitGoAssemblyPackage(TranslationUnit{Source: source + "\n"}, compile.TargetSpec{}, "other", map[string]string{"f": "main"}); err != nil {
			t.Errorf("%s: main in a non-main package was rejected: %v", source, err)
		}
	}

	if runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("Go assembly execution requires Linux amd64 or arm64")
	}
	sums, err := os.ReadFile("go.sum")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, source string
		foreign      bool
	}{
		{"direct", "void f(void) {}\n", false},
		{"foreign", "void f(void) { static int n; if (n++ == 0) f(); }\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			decl, asm, err := EmitGoAssemblyPackage(TranslationUnit{Source: tc.source}, compile.TargetSpec{}, "main", map[string]string{"f": "main"})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(decl, "github.com/ebitengine/purego") != tc.foreign {
				t.Fatalf("unexpected wrapper path: %s", decl)
			}
			dir := t.TempDir()
			for name, body := range map[string]string{
				"go.mod":   "module fixture\n\ngo 1.26.0\n\nrequire github.com/ebitengine/purego v0.12.0-alpha.2\n",
				"go.sum":   string(sums),
				"entry.go": decl,
				"entry.s":  asm,
			} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "run", "-mod=mod", ".")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("run generated main: %v\n%s", err, output)
			}
		})
	}
}
