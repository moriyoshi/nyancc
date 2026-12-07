//go:build linux && (amd64 || arm64)

package nyancc

import (
	"debug/elf"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestEmitObjectLinksCTranslationUnits(t *testing.T) {
	const first = `
#include <stdarg.h>
extern long ext;
int check_message(const char *);
long sum9(long, long, long, long, long, long, long, long, long);
long external(long);
struct Pair { double x; long y; };
struct Pair increment(struct Pair p);
static long (*indirect)(long) = external;
static long *address = &ext;
static long number = 2;
static long local(long n) { return n + number; }
long scratch;
long evaluate(long n) {
  volatile long saved[2] = {local(n), *address};
  scratch = indirect(saved[0]);
  return scratch + saved[1] + sum9(1,2,3,4,5,6,7,8,9);
}
struct Pair transform(struct Pair p) {
  p = increment(p);
  p.y += local(1);
  return p;
}
long tally(int count, ...) {
  va_list list;
  va_start(list, count);
  long sum = 0;
  for (int i = 0; i < count; ++i) sum += va_arg(list, int);
  va_end(list);
  return sum;
}
int announce(void) { return check_message("Nyancc linked object"); }
`
	const second = `
struct Pair { double x; long y; };
long ext = 9;
long external(long n) { return 2 * n; }
long sum9(long a, long b, long c, long d, long e, long f, long g, long h, long i) {
  return a + 2*b + c + d + e + f + g + h + i;
}
struct Pair increment(struct Pair p) {
  p.x += 0.5;
  p.y += 20;
  return p;
}
`
	const caller = `
struct Pair { double x; long y; };
extern long evaluate(long), scratch, tally(int, ...);
extern struct Pair transform(struct Pair);
extern int announce(void);
int check_message(const char *s) {
  const char *expected = "Nyancc linked object";
  while (*s && *s == *expected) { ++s; ++expected; }
  return *s != *expected;
}
int main(void) {
  if (scratch != 0 || evaluate(3) != 66 || scratch != 10) return 1;
  struct Pair input = { 4.0, 19 }, result = transform(input);
  if (result.x != 4.5 || result.y != 42) return 2;
  if (tally(8, 1,2,3,4,5,6,7,14) != 42) return 3;
  return announce();
}
`
	dir := t.TempDir()
	firstPath := writeObjectFixture(t, dir, "first.o", first, abi.C)
	secondPath := writeObjectFixture(t, dir, "second.o", second, abi.C)
	callerPath := filepath.Join(dir, "main.c")
	if err := os.WriteFile(callerPath, []byte(caller), 0600); err != nil {
		t.Fatal(err)
	}
	linkObjectFixtures(t, dir, callerPath, firstPath, secondPath)
}

func TestEmitObjectGoRegisterEntry(t *testing.T) {
	dir := t.TempDir()
	object := writeObjectFixture(t, dir, "go.o", `
long base = 1;
long visits;
static long constant(void) { return 1; }
static long helper(long x, long y) { return x * 10 + y; }
static long nested(long x, long y) { ++visits; return helper(x, y); }
static long twice(long x) { return x + x; }
static long narrow(signed char x) { return x; }
long go_register_entry(long x, long y) {
  return nested(x, y) + twice(base++) + narrow(255) + constant();
}
long go_value_choice(long x, long y) { return 100 + (x ? y : x); }
long go_choice(long x, long y) { return x ? (y ? 11 : 22) : (y ? 33 : 44); }
long go_or(long x, long *p) { return x || ++*p; }
long go_and(long x, long *p) { return x && ++*p; }
long go_conditional(long x, long *p) { return x ? ++*p : 17; }
`, abi.Go)
	// A native caller switches from the C convention to Go's register
	// convention at the call site so both register choices are exercised.
	const bridge = `
.text
.macro bridge_for name, target
.globl \name
\name:
#ifdef __x86_64__
  push %rbx
  mov %rdi, %rax
  mov %rsi, %rbx
  call \target
  pop %rbx
  ret
#else
  b \target
#endif
.endm
bridge_for bridge, go_register_entry
bridge_for bridge_value_choice, go_value_choice
bridge_for bridge_choice, go_choice
bridge_for bridge_or, go_or
bridge_for bridge_and, go_and
bridge_for bridge_conditional, go_conditional
.section .note.GNU-stack,"",%progbits
`
	bridgePath := filepath.Join(dir, "bridge.S")
	if err := os.WriteFile(bridgePath, []byte(bridge), 0600); err != nil {
		t.Fatal(err)
	}
	callerPath := filepath.Join(dir, "main.c")
	const caller = `
extern long bridge(long, long), bridge_choice(long, long), bridge_value_choice(long, long), visits;
extern long bridge_or(long, long *), bridge_and(long, long *), bridge_conditional(long, long *);
int main(void) {
  if (bridge(3, 10) != 42 || bridge(5, 6) != 60 || visits != 2) return 1;
  if (bridge_value_choice(1, 5) != 105 || bridge_value_choice(0, 5) != 100) return 8;
  if (bridge_choice(1, 1) != 11 || bridge_choice(1, 0) != 22 ||
      bridge_choice(0, 1) != 33 || bridge_choice(0, 0) != 44) return 2;
  long v = 0;
  if (bridge_or(1, &v) != 1 || v != 0) return 3;
  if (bridge_or(0, &v) != 1 || v != 1) return 4;
  if (bridge_and(0, &v) != 0 || v != 1) return 5;
  if (bridge_and(1, &v) != 1 || v != 2) return 6;
  if (bridge_conditional(0, &v) != 17 || v != 2) return 7;
  if (bridge_conditional(1, &v) != 3 || v != 3) return 8;
  return 0;
}
`
	if err := os.WriteFile(callerPath, []byte(caller), 0600); err != nil {
		t.Fatal(err)
	}
	linkObjectFixtures(t, dir, callerPath, bridgePath, object)
}

func writeObjectFixture(t *testing.T, dir, name, source string, flavor abi.Flavor) string {
	t.Helper()
	object, err := EmitObject(TranslationUnit{Source: source + "\n", Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}}, compile.TargetSpec{}, flavor)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, object, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func linkObjectFixtures(t *testing.T, dir string, sources ...string) {
	t.Helper()
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("C compiler unavailable")
	}
	output := filepath.Join(dir, "program")
	// Supply a startup symbol so the same probe works with native GCC and
	// bare cross compilers that have no target CRT or libc development files.
	const startup = `
.text
.globl _start
_start:
#ifdef __x86_64__
  call main
  mov %eax, %edi
  mov $60, %eax
  syscall
#else
  bl main
  mov x8, #93
  svc #0
#endif
.section .note.GNU-stack,"",%progbits
`
	startupPath := filepath.Join(dir, "start.S")
	if err := os.WriteFile(startupPath, []byte(startup), 0600); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"-nostdlib", "-fno-stack-protector", "-fPIE", "-pie", "-Wl,-z,text", "-o", output, startupPath}, sources...)
	if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
		t.Fatalf("link fixture: %v\n%s", err, out)
	}
	image, err := elf.Open(output)
	if err != nil {
		t.Fatal(err)
	}
	defer image.Close()
	if image.Type != elf.ET_DYN {
		t.Fatalf("expected a position-independent executable, got %s", image.Type)
	}
	out, err := exec.Command(output).CombinedOutput()
	if err != nil {
		t.Fatalf("run linked fixture: %v\n%s", err, out)
	}
}
