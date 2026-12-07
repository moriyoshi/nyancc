package nyancc

import (
	"runtime"
	"testing"
	"testing/fstest"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileFunctionABIs(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	tests := []struct {
		name   string
		source string
		args   []uintptr
		bits   uint
		want   uint64
	}{
		{"arithmetic", "#define TWICE(x) ((x) * 2)\nint add(int a, int b) { return TWICE(a) + b; }\n", []uintptr{20, 2}, 32, 42},
		{"signed widening", "long add(int a, long b) { return a + b; }\n", []uintptr{0xfffffffb, 12}, 64, 7},
		{"unsigned widening", "long add(unsigned int a, long b) { return a + b; }\n", []uintptr{0xffffffff, 2}, 64, 0x100000001},
		{"signed division", "int divide(int a, int b) { return a / b; }\n", []uintptr{0xffffffeb, 4}, 32, 0xfffffffb},
		{"conditional preprocessing", "#define ENABLED 2\n#if defined(ENABLED) && ENABLED > 1\nint f(void) { return 42; }\n#else\n#error wrong branch\n#endif\n", nil, 32, 42},
		{"branch and merge", "int f(int n) { if (n < 0) return 2; else { 12; } return n + 40; }\n", []uintptr{2}, 32, 42},
		{"both branches return", "int f(int n) { if (n) return 42; else return 9; }\n", []uintptr{1}, 32, 42},
		{"else branch returns", "int f(int n) { if (n) return 42; else return 9; }\n", []uintptr{0}, 32, 9},
		{"nested condition", "int f(int n) { return n != 0 && 10 / n > 1 ? 10 / n : (n < 0 ? 1 : 42); }\n", []uintptr{0}, 32, 42},
		{"nested condition selected arm", "int f(int n) { return n != 0 && 10 / n > 1 ? 10 / n : (n < 0 ? 1 : 42); }\n", []uintptr{2}, 32, 5},
		{"unsigned comparison", "int f(int left, unsigned int right) { return left < right; }\n", []uintptr{0xffffffff, 1}, 32, 0},
		{"wide shift count", "unsigned int f(unsigned int word, long count) { return word >> count; }\n", []uintptr{0x80000000, 31}, 32, 1},
		{"logical input retains full width", "int f(unsigned long n) { return !n; }\n", []uintptr{^uintptr(0) &^ 0xffffffff}, 32, 0},
		{"locals break and continue", "int f(int n) { int total = 0; while (n > 0) { n = n - 1; if (n == 3) continue; if (n == 0) break; total = total + n; } return total; }\n", []uintptr{7}, 32, 18},
		{"nested scope and assignment result", "int f(int a) { int b = 7; { int b = 40; a = b; } return b = a + 2; }\n", []uintptr{0}, 32, 42},
		{"assignment converts before returning", "int f(void) { unsigned char c = 0; return c = 258; }\n", nil, 32, 2},
		{"logical short circuit enters right side", "int f(int flag) { int x=1; flag && (x=2); !flag || (x=x+40); return x; }\n", []uintptr{1}, 32, 42},
		{"logical short circuit skips right side", "int f(int flag) { int x=1; flag && (x=2); !flag || (x=x+40); return x; }\n", []uintptr{0}, 32, 1},
		{"conditional evaluates only selected arm", "int f(int n) { int x=0; n ? (x=42) : (x=19); return x; }\n", []uintptr{1}, 32, 42},
		{"character constant", "int f(void) { return '\\x2a'; }\n", nil, 32, 42},
		{"main fallthrough", "int main(void) { }\n", nil, 32, 0},
		{"narrow return", "unsigned char f(int a) { return a; }\n", []uintptr{0x123}, 8, 0x23},
	}
	for _, convention := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		for _, tc := range tests {
			t.Run(convention.name+"/"+tc.name, func(t *testing.T) {
				code, err := CompileFunction(tc.source, compile.TargetSpec{}, convention.abi)
				if err != nil {
					t.Fatal(err)
				}
				defer code.Close()
				got, err := code.Call(tc.args...)
				if err != nil {
					t.Fatal(err)
				}
				mask := (uint64(1) << tc.bits) - 1
				if value := uint64(got) & mask; value != tc.want {
					t.Fatalf("got %#x, want %#x", value, tc.want)
				}
			})
		}
	}
}

func TestCompileFunctionInvalidSource(t *testing.T) {
	if _, err := CompileFunction("int broken( {\n", compile.TargetSpec{}, abi.C); err == nil {
		t.Fatal("expected an error for invalid source")
	}
}

// A 386 target lowers in a 386 process (the JIT) and in a 64-bit one (-c
// objects); a 64-bit target does not lower in a 386 process.
func TestLowerFunctionILP32Targets(t *testing.T) {
	_, err := LowerFunction("int f(void) { return 1; }\n", compile.TargetSpec{Architecture: "386"}, abi.C)
	if err != nil {
		t.Fatalf("386 target: %v", err)
	}
	_, err = LowerFunction("int f(void) { return 1; }\n", compile.TargetSpec{Architecture: "amd64"}, abi.C)
	if runtime.GOARCH == "386" && err == nil {
		t.Fatal("a 386 process lowered code for a 64-bit target")
	}
}

func TestCompiledGoABIAsTypedGoFunction(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("typed Go entry smoke test runs on the primary NyanJIT targets")
	}
	source := "int add(int a, int b) { return a + b; }\n"
	code, err := CompileFunction(source, compile.TargetSpec{}, abi.Go)
	if err != nil {
		t.Fatal(err)
	}
	defer code.Close()
	var add func(int32, int32) int32
	if err := code.Func(&add); err != nil {
		t.Fatal(err)
	}
	if got := add(-9, 51); got != 42 {
		t.Fatalf("typed Go entry returned %d, want 42", got)
	}
}

func requireJITHost(t testing.TB) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("nyanjit execution requires Linux")
	}
	switch runtime.GOARCH {
	case "amd64", "arm64", "riscv64", "ppc64le", "loong64", "386":
	default:
		t.Skip("nyanjit execution is unsupported on this host")
	}
}

func TestCompileSourceWithHeaders(t *testing.T) {
	requireJITHost(t)
	opts := SourceOptions{
		Name: "project/main.c",
		IncludeFS: fstest.MapFS{
			"project/config.h": {Data: []byte("#define ANSWER <values.h>\n")},
			"include/values.h": {Data: []byte("#if 'A' == 65\n#define VALUE 42\n#endif\n")},
		},
		IncludePaths: []string{"include"},
	}
	source := "#include \"config.h\"\n#include ANSWER\nint f(void) { return VALUE; }\n"
	code, err := CompileSource(source, opts, compile.TargetSpec{}, abi.C)
	if err != nil {
		t.Fatal(err)
	}
	defer code.Close()
	result, err := code.Call()
	if err != nil {
		t.Fatal(err)
	}
	if int32(result) != 42 {
		t.Fatalf("C entry returned %d, want 42", int32(result))
	}
}

// A Go entry's words carry the C signedness: a signed C integer is a
// WordSigned word, an unsigned one WordUnsigned, and NyanJIT binds a Go
// function type only when the signedness agrees.
func TestCompiledGoABIEntrySignedness(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("typed Go entry test runs on the primary NyanJIT targets")
	}
	code, err := CompileFunction("short narrow(signed char a, short b) { return a + b; }\n", compile.TargetSpec{}, abi.Go)
	if err != nil {
		t.Fatal(err)
	}
	defer code.Close()
	var narrow func(int8, int16) int16
	if err := code.Func(&narrow); err != nil {
		t.Fatal(err)
	}
	if got := narrow(-3, -100); got != -103 {
		t.Fatalf("narrow(-3, -100) = %d", got)
	}
	var unsigned func(uint8, uint16) uint16
	if err := code.Func(&unsigned); err == nil {
		t.Fatal("signed C parameters bound to unsigned Go types")
	}

	code, err = CompileFunction("unsigned long wide(unsigned char a, unsigned long b) { return a + b; }\n", compile.TargetSpec{}, abi.Go)
	if err != nil {
		t.Fatal(err)
	}
	defer code.Close()
	var wide func(uint8, uint64) uint64
	if err := code.Func(&wide); err != nil {
		t.Fatal(err)
	}
	if got := wide(200, 100); got != 300 {
		t.Fatalf("wide(200, 100) = %d", got)
	}
	var signed func(int8, int64) int64
	if err := code.Func(&signed); err == nil {
		t.Fatal("unsigned C parameters bound to signed Go types")
	}
}
