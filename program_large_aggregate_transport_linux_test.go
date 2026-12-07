//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ebitengine/purego"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/moriyoshi/nyanjit/compile"
)

// Exercise both the first and last bytes of an aggregate passed on the C
// stack (AMD64) or indirectly (ARM64), including the variadic path.
func TestLargeAggregateCallTransport(t *testing.T) {
	requireJITHost(t)
	const source = `
#include <stdarg.h>
struct Big { unsigned char bytes[256]; };
int take(struct Big b, int tail) {
    int sum = b.bytes[0] + b.bytes[255] + tail;
    b.bytes[0] = 99;
    return sum;
}
int take_var(int marker, ...) {
    va_list ap;
    va_start(ap, marker);
    struct Big b = va_arg(ap, struct Big);
    int tail = va_arg(ap, int);
    va_end(ap);
    return b.bytes[0] + b.bytes[255] + tail + marker;
}
int call(struct Big *p) { return take(*p, 5) + p->bytes[0]; }
int call_var(struct Big *p) { return take_var(3, *p, 5); }
`
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, flavor, NativeSymbols{})
		if err != nil {
			t.Fatalf("%v: compile: %v", flavor, err)
		}
		var arg [256]byte
		arg[0], arg[255] = 11, 23
		for _, tc := range []struct {
			name string
			want uintptr
		}{{"call", 50}, {"call_var", 42}} {
			got, err := p.Call(tc.name, execution.Words(&arg[0])...)
			if err != nil || got != tc.want {
				t.Fatalf("%v: %s = %d, %v; want %d", flavor, tc.name, got, err, tc.want)
			}
		}
		if arg[0] != 11 {
			t.Fatalf("%v: argument modified: %d", flavor, arg[0])
		}
		p.Close()
	}
}

func TestLargeAMD64OutboundAdapterSize(t *testing.T) {
	code, frame, err := outboundCallAMD64(6, 8, 4096, 16, abiRecordReturn{})
	if err != nil {
		t.Fatal(err)
	}
	if len(code) > 512 {
		t.Fatalf("adapter code size = %d bytes; want bounded size", len(code))
	}
	if frame < 32768 {
		t.Fatalf("adapter frame = %d; want at least 32768", frame)
	}
}

// Both nested and variadic calls must preserve their own copies, whether
// the ABI passes the object indirectly or places it on the native stack.
func TestHugeAggregateTransport(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	const source = `
#include <stdarg.h>
struct Big { unsigned char bytes[32768]; };
int take(struct Big b, int tail) { int sum=b.bytes[0]+b.bytes[32767]+tail; b.bytes[0]=99; return sum; }
int take_var(int marker, ...) { va_list ap; va_start(ap, marker); struct Big b=va_arg(ap,struct Big); int tail=va_arg(ap,int); va_end(ap); return b.bytes[0]+b.bytes[32767]+tail+marker; }
struct Big copy(struct Big b) { b.bytes[1234]=77; return b; }
int call(struct Big *p) { return take(*p,5)+p->bytes[0]; }
int call_var(struct Big *p) { return take_var(3,*p,5); }
`
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, flavor, NativeSymbols{})
		if err != nil {
			t.Fatalf("%v: compile: %v", flavor, err)
		}
		arg := make([]byte, 32768)
		arg[0], arg[len(arg)-1] = 11, 23
		for _, tc := range []struct {
			name string
			want uintptr
		}{{"call", 50}, {"call_var", 42}} {
			got, err := p.Call(tc.name, execution.Words(&arg[0])...)
			if err != nil || got != tc.want {
				t.Fatalf("%v: %s = %d, %v; want %d", flavor, tc.name, got, err, tc.want)
			}
		}
		result := make([]byte, len(arg))
		_, err = p.CallWithRecords("copy", result, []RecordCallArgument{{Record: arg}})
		if err != nil || result[0] != 11 || result[len(result)-1] != 23 || result[1234] != 77 || arg[0] != 11 || arg[1234] != 0 {
			t.Fatalf("%v: copy result %d,%d,%d input %d,%d: %v", flavor, result[0], result[len(result)-1], result[1234], arg[0], arg[1234], err)
		}
		p.Close()
	}
}

// Exercise native ABI interoperability between independently compiled code
// and generated entries, in both directions.
func TestHugeAggregateNativeEntry(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("C compiler unavailable")
	}
	machine, err := exec.Command(cc, "-dumpmachine").Output()
	target := string(machine)
	if err != nil || (runtime.GOARCH == "amd64" && !strings.HasPrefix(target, "x86_64")) || (runtime.GOARCH == "arm64" && !strings.HasPrefix(target, "aarch64")) {
		t.Skipf("native compiler target %q unavailable: %v", strings.TrimSpace(target), err)
	}
	const native = `
struct Big { unsigned char bytes[32768]; };
int call_direct(int (*f)(struct Big,int), struct Big *p) { return f(*p,5); }
int call_var(int (*f)(int,...), struct Big *p) { return f(3,*p,5); }
int call_return(struct Big (*f)(struct Big *), struct Big *p) { struct Big r=f(p); return r.bytes[0]+r.bytes[1234]+r.bytes[32767]; }
struct Big native_modify(struct Big b, int n) { b.bytes[1234] = n; return b; }
int native_variadic(int n, ...) {
    __builtin_va_list ap;
    __builtin_va_start(ap, n);
    double left = __builtin_va_arg(ap, double);
    struct Big b = __builtin_va_arg(ap, struct Big);
    double right = __builtin_va_arg(ap, double);
    __builtin_va_end(ap);
    return n == 5 && left == 1.25 && right == 2.5 && b.bytes[0] == 11 && b.bytes[32767] == 23;
}
extern int _setjmp(void *) __attribute__((returns_twice));
extern void longjmp(void *, int) __attribute__((noreturn));
void native_jump(void *saved, int value) { longjmp(saved, value); }
int native_checkpoint(void (*jump)(void *)) {
    _Alignas(16) unsigned char saved[512];
    if (_setjmp(saved) == 0) { jump(saved); return -1; }
    return 42;
}
`
	dir := t.TempDir()
	src, so := filepath.Join(dir, "fixture.c"), filepath.Join(dir, "fixture.so")
	if err := os.WriteFile(src, []byte(native), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(cc, "-std=c11", "-O2", "-shared", "-fPIC", "-o", so, src).CombinedOutput(); err != nil {
		t.Fatalf("native fixture: %v\n%s", err, out)
	}
	lib, err := purego.Dlopen(so, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Fatal(err)
	}
	defer purego.Dlclose(lib)
	callers := map[string]func(uintptr, *byte) int32{}
	for _, name := range []string{"call_direct", "call_var", "call_return"} {
		sym, err := purego.Dlsym(lib, name)
		if err != nil {
			t.Fatal(err)
		}
		var f func(uintptr, *byte) int32
		purego.RegisterFunc(&f, sym)
		callers[name] = f
	}
	functions := make(map[string]uintptr)
	for _, name := range []string{"native_modify", "native_variadic", "native_jump"} {
		functions[name], err = purego.Dlsym(lib, name)
		if err != nil {
			t.Fatal(err)
		}
	}
	checkpoint, err := purego.Dlsym(lib, "native_checkpoint")
	if err != nil {
		t.Fatal(err)
	}
	var runCheckpoint func(uintptr) int32
	purego.RegisterFunc(&runCheckpoint, checkpoint)
	const source = `
#include <stdarg.h>
#include <setjmp.h>
struct Big { unsigned char bytes[32768]; };
int direct(struct Big b,int tail) { int sum=b.bytes[0]+b.bytes[32767]+tail; b.bytes[0]=99; return sum; }
int variadic(int marker,...) { va_list ap; va_start(ap,marker); struct Big b=va_arg(ap,struct Big); int tail=va_arg(ap,int); va_end(ap); return b.bytes[0]+b.bytes[32767]+tail+marker; }
struct Big result(struct Big *p) { struct Big b=*p; b.bytes[1234]=77; return b; }
extern struct Big native_modify(struct Big, int);
extern int native_variadic(int, ...);
// The checkpoint is the native library's, so the jump is its native longjmp
// over this frame: nyancc's own jmp_buf is not readable by glibc and the reverse.
extern void native_jump(void *, int);
int call_native(struct Big *p) {
    struct Big b = native_modify(*p, 77);
    return b.bytes[0] == 11 && b.bytes[1234] == 77 && b.bytes[32767] == 23 &&
        native_variadic(5, 1.25, *p, 2.5);
}
void discard(jmp_buf saved) {
    volatile char storage[32768];
    storage[32767] = 1;
    native_jump(saved, storage[32767]);
}
`
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, flavor, NativeSymbols{Functions: functions})
		if err != nil {
			t.Fatalf("%v: compile: %v", flavor, err)
		}
		arg := make([]byte, 32768)
		arg[0], arg[len(arg)-1] = 11, 23
		for _, tc := range []struct {
			caller, entry string
			want          int32
		}{{"call_direct", "direct", 39}, {"call_var", "variadic", 42}, {"call_return", "result", 111}} {
			entry, err := p.CEntryAddress(tc.entry)
			if err != nil {
				t.Fatal(err)
			}
			got := callers[tc.caller](entry, &arg[0])
			if got != tc.want {
				t.Fatalf("%v: %s = %d; want %d", flavor, tc.entry, got, tc.want)
			}
		}
		assertProgramResult(t, p, "call_native", 1, execution.Words(&arg[0])...)
		discard, err := p.CEntryAddress("discard")
		if err != nil {
			t.Fatal(err)
		}
		if got := runCheckpoint(discard); got != 42 {
			t.Fatalf("%v: native checkpoint returned %d", flavor, got)
		}
		if arg[0] != 11 || arg[1234] != 0 {
			t.Fatalf("%v: original argument modified", flavor)
		}
		p.Close()
	}
}

func TestHugeAggregateRecordReturn(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	const source = `
struct Big { unsigned char bytes[32768]; };
struct Big result(struct Big *p) { struct Big b=*p; b.bytes[1234]=77; return b; }
`
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, flavor, NativeSymbols{})
		if err != nil {
			t.Fatalf("%v: compile: %v", flavor, err)
		}
		input, result := make([]byte, 32768), make([]byte, 32768)
		input[0], input[len(input)-1] = 11, 23
		_, err = p.CallWithRecords("result", result, []RecordCallArgument{{Word: execution.Words(&input[0])[0]}})
		if err != nil || result[0] != 11 || result[1234] != 77 || result[len(result)-1] != 23 || input[1234] != 0 {
			t.Fatalf("%v: result %d,%d,%d input %d: %v", flavor, result[0], result[1234], result[len(result)-1], input[1234], err)
		}
		p.Close()
	}
}
