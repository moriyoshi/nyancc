//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestLargeAutomaticStorage(t *testing.T) {
	requireJITHost(t)
	libc, err := purego.Dlopen("libc.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Skipf("GNU libc unavailable: %v", err)
	}
	defer purego.Dlclose(libc)
	allocate, err := purego.Dlsym(libc, "posix_memalign")
	if err != nil {
		t.Fatal(err)
	}
	// Keep the checkpoint and callback driver in a separate compiled program.
	// Allocation hooks detect accidental heap storage for fixed objects.
	provider, err := CompileProgramWithSymbols([]TranslationUnit{{Source: `
#include <stdlib.h>
int posix_memalign(void **, unsigned long, unsigned long);
static int outstanding, allocated;
int tracked_alloc(void **ptr, unsigned long align, unsigned long bytes) {
    int status = posix_memalign(ptr, align, bytes);
    if (!status) { ++outstanding; ++allocated; }
    return status;
}
void tracked_free(void *ptr) { if (ptr) --outstanding; free(ptr); }
int live(void) { return outstanding; }
int total(void) { return allocated; }
void invoke_callback(void (*callback)(void)) { callback(); }
`, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, abi.C, NativeSymbols{Functions: map[string]uintptr{"posix_memalign": allocate}})
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Close()
	functions := make(map[string]uintptr, 2)
	for symbol, name := range map[string]string{vlaAllocSymbol: "tracked_alloc", vlaFreeSymbol: "tracked_free"} {
		address, err := provider.CEntryAddress(name)
		if err != nil {
			t.Fatal(err)
		}
		functions[symbol] = address
	}
	callback, err := provider.CEntryAddress("invoke_callback")
	if err != nil {
		t.Fatal(err)
	}
	functions["invoke_callback"] = callback
	const source = `
#include <setjmp.h>
#include <stdint.h>
static jmp_buf checkpoint;
static void jump_back(void) { longjmp(checkpoint, 1); }

int initialized(void) {
    alignas(64) volatile signed char a[32767] = { [0] = 17, [32766] = 25 };
    return (uintptr_t)a % 64 == 0 && a[1] == 0 && a[32000] == 0 && a[0] + a[32766] == 42;
}
int bypass_declaration(void) {
    goto inside;
    {
        char a[32767];
    inside:
        a[0] = 17;
        a[32766] = 25;
        return a[0] + a[32766] == 42;
    }
}
int recursive(int depth) {
    volatile int a[8192];
    a[8191] = depth;
    if (depth == 0) return 1;
    int ok = recursive(depth - 1);
    return ok && a[8191] == depth;
}
void invoke_callback(void (*callback)(void));
static void callback_jump(void) {
    volatile char a[8192];
    a[8191] = 1;
    longjmp(checkpoint, a[8191]);
}
int callback_resume(void) {
    volatile char a[8192];
    a[8191] = 42;
    if (setjmp(checkpoint) == 0) invoke_callback(callback_jump);
    return a[8191] == 42;
}
static void discard_frames(int depth) {
    volatile char a[8192];
    a[8191] = depth;
    if (depth) discard_frames(depth - 1);
    else longjmp(checkpoint, 7);
}
int cross_frame_resume(void) {
    volatile char a[8192];
    a[8191] = 42;
    if (setjmp(checkpoint) == 0) discard_frames(2);
    return a[8191] == 42;
}
int resume(void) {
    volatile char a[32767];
    a[32766] = 42;
    if (setjmp(checkpoint) == 0) jump_back();
    return a[32766] == 42;
}
void abandon(jmp_buf outside) {
    volatile char a[32767];
    a[32766] = 1;
    longjmp(outside, a[32766]);
}
// The checkpoint is in the same program as the jump: a jmp_buf belongs to the
// program that filled it (its key and thread token), which the other
// functions that use callbacks from the allocation-tracking provider avoid.
int invoke_abandon(void (*callback)(jmp_buf)) {
    jmp_buf outside;
    if (setjmp(outside) == 0) { callback(outside); return -1; }
    return 42;
}
void fallthrough(void) {
    volatile char a[32767];
    a[32766] = 42;
}
`
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			program, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders(), Hosted: true}}}, compile.TargetSpec{}, tc.flavor, NativeSymbols{Functions: functions})
			if err != nil {
				t.Fatal(err)
			}
			defer program.Close()
			assertProgramResult(t, program, "initialized", 1)
			assertProgramResult(t, program, "bypass_declaration", 1)
			assertProgramResult(t, program, "recursive", 1, 4)
			assertProgramResult(t, program, "resume", 1)
			assertProgramResult(t, program, "cross_frame_resume", 1)
			assertProgramResult(t, program, "callback_resume", 1)
			abandon, err := program.CEntryAddress("abandon")
			if err != nil {
				t.Fatal(err)
			}
			assertProgramResult(t, program, "invoke_abandon", 42, abandon)
			if _, err := program.Call("fallthrough"); err != nil {
				t.Fatal(err)
			}
			assertProgramResult(t, provider, "live", 0)
			assertProgramResult(t, provider, "total", 0)
		})
	}
}
