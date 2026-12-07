//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/moriyoshi/nyanjit/backend/abi"
)

// Tests of <nyancc/go.h> (docs/GOROUTINES.md): the runtime of go_runtime.go
// driven by go_abi C code. Every wait is bounded; a hang is a failure.

// goRTNotes collects the values that C code reports through the test's note
// call-out.
var goRTNotes struct {
	sync.Mutex
	values []int32
}

//go:noinline
func goRTNote(v int32) {
	goRTNotes.Lock()
	goRTNotes.values = append(goRTNotes.values, v)
	goRTNotes.Unlock()
}

func goRTTakeNotes() []int32 {
	goRTNotes.Lock()
	defer goRTNotes.Unlock()
	v := goRTNotes.values
	goRTNotes.values = nil
	return v
}

const goRTPrelude = `#include <nyancc/go.h>
typedef long long ll;
extern "Go" void note(int);
`

func goRTProgram(t testing.TB, source string) *Program {
	t.Helper()
	program, err := CompileProgramWithSymbols(goABIUnits(goRTPrelude+source), defaultSpec(), abiC(), NativeSymbols{
		GoFunctions: map[string]any{"note": goRTNote},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := program.Close(); err != nil {
			t.Error(err)
		}
	})
	goRTTakeNotes()
	return program
}

// within fails the test when f has not returned after d.
func within(t testing.TB, d time.Duration, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s: not finished after %v", what, d)
	}
}

// panics runs f and returns the text of its panic, or "" when there is none.
func panics(f func()) (text string) {
	defer func() {
		if r := recover(); r != nil {
			text = fmt.Sprint(r)
		}
	}()
	f()
	return ""
}

// goRTPipelineOracle is the pipeline of the C program below in Go: a
// generator, a squaring stage and a hashing sink on goroutines and channels.
func goRTPipelineOracle(n, capacity int) int64 {
	a, b := make(chan int64, capacity), make(chan int64, capacity)
	res := make(chan int64, 1)
	go func() {
		for i := int64(1); i <= int64(n); i++ {
			a <- i * 7 % 1013
		}
		close(a)
	}()
	go func() {
		for v := range a {
			b <- v*v + 3
		}
		close(b)
	}()
	go func() {
		h := int64(17)
		for v := range b {
			h = (h*31 + v) % 1000000007
		}
		res <- h
	}()
	return <-res
}

const goRTPipeline = `
[[nyancc::go_abi]] void gen(go_chan out, int n) {
  ll *p = __nyancc_alloca(8);
  for (int i = 1; i <= n; i++) { *p = (ll)i * 7 % 1013; if (!go_chan_send(out, p)) return; }
  go_chan_close(out);
}
[[nyancc::go_abi]] void stage(go_chan in, go_chan out) {
  ll *p = __nyancc_alloca(8);
  while (go_chan_recv(in, p)) { *p = *p * *p + 3; if (!go_chan_send(out, p)) return; }
  go_chan_close(out);
}
[[nyancc::go_abi]] void sink(go_chan in, go_chan res) {
  ll *p = __nyancc_alloca(8);
  ll h = 17;
  while (go_chan_recv(in, p)) h = (h * 31 + *p) % 1000000007;
  *p = h;
  go_chan_send(res, p);
}
[[nyancc::go_abi]] int pipeline(int n, int cap) {
  go_chan a = go_chan_make(8, cap), b = go_chan_make(8, cap), r = go_chan_make(8, 1);
  GO(sink, b, r);
  GO(stage, a, b);
  GO(gen, a, n);
  ll *p = __nyancc_alloca(8);
  go_chan_recv(r, p);
  go_chan_free(a); go_chan_free(b); go_chan_free(r);
  return (int)*p;
}
`

// A producer, a transformer and a consumer, all go_abi C code on their own
// goroutines, over unbuffered and buffered channels, against the same
// computation written in Go.
func TestGoChannelPipeline(t *testing.T) {
	program := goRTProgram(t, goRTPipeline)
	for _, procs := range []int{1, 4} {
		old := runtime.GOMAXPROCS(procs)
		for _, capacity := range []int{0, 1, 64} {
			for _, n := range []int{1, 1000, 20000} {
				want := goRTPipelineOracle(n, capacity)
				within(t, 60*time.Second, "pipeline", func() {
					got, err := program.Call("pipeline", uintptr(n), uintptr(capacity))
					if err != nil {
						t.Error(err)
					} else if int64(int32(got)) != want {
						t.Errorf("procs %d cap %d n %d: pipeline = %d, want %d", procs, capacity, n, int32(got), want)
					}
				})
			}
		}
		runtime.GOMAXPROCS(old)
	}
}

// 1,000 goroutines park on one channel at once, then all run.
func TestGoThousandGoroutines(t *testing.T) {
	program := goRTProgram(t, `
static go_chan gate, results;
[[nyancc::go_abi]] void worker(int id) {
  char *g = __nyancc_alloca(1);
  ll *p = __nyancc_alloca(8);
  if (!go_chan_recv(gate, g)) { *p = (ll)id * id; go_chan_send(results, p); }
}
[[nyancc::go_abi]] int start(int n) {
  gate = go_chan_make(1, 0);
  results = go_chan_make(8, 0);
  for (int i = 0; i < n; i++) GO(worker, i);
  return n;
}
[[nyancc::go_abi]] int release(void) { go_chan_close(gate); return 0; }
[[nyancc::go_abi]] int collect(int n) {
  ll *p = __nyancc_alloca(8);
  ll s = 0;
  for (int i = 0; i < n; i++) { go_chan_recv(results, p); s += *p; }
  return (int)s;
}
`)
	const n = 1000
	before := runtime.NumGoroutine()
	within(t, 30*time.Second, "start", func() {
		if _, err := program.Call("start", n); err != nil {
			t.Error(err)
		}
	})
	deadline := time.Now().Add(20 * time.Second)
	for runtime.NumGoroutine() < before+n && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := runtime.NumGoroutine(); got < before+n {
		t.Fatalf("only %d goroutines parked (started from %d)", got-before, before)
	}
	if _, err := program.Call("release"); err != nil {
		t.Fatal(err)
	}
	var got uintptr
	within(t, 30*time.Second, "collect", func() {
		var err error
		if got, err = program.Call("collect", n); err != nil {
			t.Error(err)
		}
	})
	want := 0
	for i := 0; i < n; i++ {
		want += i * i
	}
	if int(int32(got)) != want {
		t.Errorf("sum of squares = %d, want %d", int32(got), want)
	}
}

// The semantics of len, cap, close and the non-blocking operations.
func TestGoChannelCloseAndTry(t *testing.T) {
	program := goRTProgram(t, `
[[nyancc::go_abi]] int run(void) {
  int *p = __nyancc_alloca(4);
  go_chan c = go_chan_make(4, 3);
  note((int)go_chan_cap(c));
  for (int i = 1; i <= 3; i++) { *p = i * 10; note(go_chan_try_send(c, p)); }
  *p = 99;
  note(go_chan_try_send(c, p));             // full: false
  note((int)go_chan_len(c));
  go_chan_close(c);
  for (int i = 0; i < 3; i++) { *p = 0; note(go_chan_recv(c, p)); note(*p); }   // drained after close
  *p = 7;
  note(go_chan_recv(c, p));                  // closed and drained: false
  note(*p);                                   // untouched
  note(go_chan_try_recv(c, p));              // -1
  note(go_shutdown());
  go_chan u = go_chan_make(4, 0);
  note(go_chan_try_send(u, p));              // no receiver: false
  note(go_chan_try_recv(u, p));              // nothing ready: 0
  note((int)go_chan_len(u));
  note((int)go_chan_cap(u));
  go_chan_free(c); go_chan_free(u);
  return 0;
}
`)
	within(t, 30*time.Second, "run", func() {
		if _, err := program.Call("run"); err != nil {
			t.Error(err)
		}
	})
	want := []int32{3, 1, 1, 1, 0, 3, 1, 10, 1, 20, 1, 30, 0, 7, -1, 0, 0, 0, 0, 0}
	if got := goRTTakeNotes(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("notes = %v, want %v", got, want)
	}
}

// A buffered channel with a goroutine on each side: try_recv sees the values
// in order and try_send fills the buffer.
func TestGoChannelTryWithGoroutines(t *testing.T) {
	program := goRTProgram(t, `
static go_chan c;
[[nyancc::go_abi]] void feeder(int n) {
  int *p = __nyancc_alloca(4);
  for (int i = 0; i < n; ) { *p = i; if (go_chan_try_send(c, p)) i++; else if (go_shutdown()) return; }
  go_chan_close(c);
}
[[nyancc::go_abi]] int drain(int n) {
  c = go_chan_make(4, 4);
  GO(feeder, n);
  int *p = __nyancc_alloca(4);
  int s = 0, got = 0;
  while (got < n) {
    int r = go_chan_try_recv(c, p);
    if (r == 1) { if (*p != got) return -1; s += *p; got++; }
    else if (r < 0) return -2;
  }
  return s;
}
`)
	within(t, 30*time.Second, "drain", func() {
		got, err := program.Call("drain", 5000)
		if err != nil {
			t.Error(err)
		} else if want := 5000 * 4999 / 2; int(int32(got)) != want {
			t.Errorf("drain = %d, want %d", int32(got), want)
		}
	})
}

// Elements of every size round-trip: the fast paths (1, 2, 4, 8 bytes), the
// reflect path and the empty element.
func TestGoChannelElementSizes(t *testing.T) {
	program := goRTProgram(t, `
[[nyancc::go_abi]] int roundtrip(int size, int cap) {
  unsigned char *a = __nyancc_alloca(size + 1), *b = __nyancc_alloca(size + 1);
  go_chan c = go_chan_make(size, cap);
  int bad = 0;
  for (int round = 0; round < cap; round++) {
    for (int j = 0; j < size; j++) a[j] = (unsigned char)(round * 31 + j * 7 + 1);
    if (!go_chan_try_send(c, a)) bad |= 1;
    for (int j = 0; j < size; j++) b[j] = 0;
    if (go_chan_len(c) != 1) bad |= 2;
    if (!go_chan_recv(c, b)) bad |= 4;
    for (int j = 0; j < size; j++) if (a[j] != b[j]) bad |= 8;
  }
  go_chan_close(c);
  if (go_chan_recv(c, b)) bad |= 16;
  go_chan_free(c);
  return bad;
}
`)
	for _, size := range []int{0, 1, 2, 3, 4, 5, 8, 9, 12, 16, 17, 24, 25, 32, 33, 100, 4096, 65535} {
		if got, err := program.Call("roundtrip", uintptr(size), 3); err != nil || got != 0 {
			t.Errorf("size %d: result %#x, error %v", size, got, err)
		}
	}
	if msg := panics(func() { program.Call("roundtrip", 65536, 1) }); !strings.Contains(msg, "65,535") {
		t.Errorf("element size 65536: %q", msg)
	}
}

// GO passes up to four integer and pointer arguments, narrow ones included.
func TestGoSpawnArguments(t *testing.T) {
	program := goRTProgram(t, `
static go_chan done;
static int sink(int v) { return v; }
[[nyancc::go_abi]] void w0(void) { note(100); go_chan_send(done, "x"); }
[[nyancc::go_abi]] void w1(long a) { note((int)a); go_chan_send(done, "x"); }
[[nyancc::go_abi]] void w2(int a, unsigned char b) { note(a * 1000 + b); go_chan_send(done, "x"); }
[[nyancc::go_abi]] void w3(const char *s, short b, int c) { note(s[1] * 10000 + b * 100 + c); go_chan_send(done, "x"); }
[[nyancc::go_abi]] int w4(int a, int b, int c, int d) { note(a + b * 2 + c * 3 + d * 4); go_chan_send(done, "x"); return 0; }
[[nyancc::go_abi]] int run(void) {
  done = go_chan_make(1, 0);
  char *t = __nyancc_alloca(1);
  GO(w0); GO(w1, -5); GO(w2, 7, 200); GO(w3, "ab", -3, 4); GO(w4, 1, 2, 3, 4);
  for (int i = 0; i < 5; i++) go_chan_recv(done, t);
  return 0;
}
`)
	within(t, 30*time.Second, "run", func() {
		if _, err := program.Call("run"); err != nil {
			t.Error(err)
		}
	})
	got := goRTTakeNotes()
	want := map[int32]bool{100: true, -5: true, 7200: true, 98*10000 - 300 + 4: true, 30: true}
	if len(got) != 5 {
		t.Fatalf("notes = %v", got)
	}
	for _, v := range got {
		if !want[v] {
			t.Errorf("unexpected note %d in %v", v, got)
		}
	}
}

// Misuse is fatal with a message that says what it was.
func TestGoRuntimeFatal(t *testing.T) {
	program := goRTProgram(t, `
static go_chan g;
void plain(void) {}
[[nyancc::go_abi]] static void hidden(void) {}
[[nyancc::go_abi]] void two(int a, int b) { note(a + b); }
[[nyancc::go_abi]] void floaty(double x) { note((int)x); }
[[nyancc::go_abi]] void many(int a, int b, int c, int d, int e) { note(a); }
[[nyancc::go_abi]] int sendClosed(void) {
  char *p = __nyancc_alloca(1);
  go_chan c = go_chan_make(1, 1);
  go_chan_close(c);
  go_chan_send(c, p);
  return 0;
}
[[nyancc::go_abi]] int closeTwice(void) { go_chan c = go_chan_make(1, 1); go_chan_close(c); go_chan_close(c); return 0; }
[[nyancc::go_abi]] int stale(void) {
  char *p = __nyancc_alloca(1);
  go_chan c = go_chan_make(1, 1);
  go_chan_free(c);
  go_chan_try_send(c, p);
  return 0;
}
[[nyancc::go_abi]] int reused(void) {
  char *p = __nyancc_alloca(1);
  go_chan c = go_chan_make(1, 1);
  go_chan_free(c);
  go_chan d = go_chan_make(1, 1);     // takes the slot: c must not reach d
  go_chan_try_send(c, p);
  return (int)d;
}
[[nyancc::go_abi]] int invented(void) { char *p = __nyancc_alloca(1); go_chan_try_send(12345, p); return 0; }
[[nyancc::go_abi]] int null(void) { char *p = __nyancc_alloca(1); go_chan_try_send(0, p); return 0; }
[[nyancc::go_abi]] int unknown(void) { GO(nosuch); return 0; }
[[nyancc::go_abi]] int notExported(void) { GO(hidden); return 0; }
[[nyancc::go_abi]] int notGoABI(void) { GO(plain); return 0; }
[[nyancc::go_abi]] int wrongCount(void) { GO(two, 1); return 0; }
[[nyancc::go_abi]] int floatParam(void) { GO(floaty, 1); return 0; }
[[nyancc::go_abi]] int tooMany(void) { GO(many, 1, 2, 3, 4); return 0; }
[[nyancc::go_abi]] int hugeCap(void) { go_chan_make(1, 0x40000000ul); return 0; }
`)
	for _, tc := range []struct{ name, want string }{
		{"sendClosed", "send on closed channel"},
		{"closeTwice", "close of closed channel"},
		{"stale", "invalid channel handle"},
		{"reused", "invalid channel handle"},
		{"invented", "invalid channel handle"},
		{"null", "invalid channel handle"},
		{"unknown", `no function "nosuch" with external linkage`},
		{"notExported", `no function "hidden" with external linkage`},
		{"notGoABI", "not a [[nyancc::go_abi]] function"},
		{"wrongCount", "1 arguments for 2 parameters"},
		{"floatParam", "integers and pointers only"},
		{"tooMany", "takes 5 parameters"},
		{"hugeCap", "too large"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if msg := panics(func() { program.Call(tc.name) }); !strings.Contains(msg, tc.want) {
				t.Errorf("panic = %q, want %q", msg, tc.want)
			}
		})
	}
}

// Program.Close with goroutines blocked in receive and send: every blocked
// operation returns false, go_shutdown() is true, and Close returns.
func TestGoProgramCloseReleasesBlocked(t *testing.T) {
	program := goRTProgram(t, `
static go_chan never, full;
[[nyancc::go_abi]] void receiver(int id) {
  ll *p = __nyancc_alloca(8);
  note(1000);
  int ok = go_chan_recv(never, p);
  note(ok ? 1 : (go_shutdown() ? 10 : 2));
}
[[nyancc::go_abi]] void sender(int id) {
  ll *p = __nyancc_alloca(8);
  note(1000);
  int ok = go_chan_send(full, p);
  note(ok ? 3 : (go_shutdown() ? 20 : 4));
}
[[nyancc::go_abi]] int start(int n) {
  never = go_chan_make(8, 0);
  full = go_chan_make(8, 0);
  for (int i = 0; i < n; i++) { GO(receiver, i); GO(sender, i); }
  return 0;
}
`)
	const n = 50
	before := runtime.NumGoroutine()
	if _, err := program.Call("start", n); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	started := func() int {
		goRTNotes.Lock()
		defer goRTNotes.Unlock()
		return len(goRTNotes.values)
	}
	for started() < 2*n && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := started(); got < 2*n {
		t.Fatalf("only %d goroutines started", got)
	}
	time.Sleep(50 * time.Millisecond) // they are blocked by now
	within(t, 30*time.Second, "Close", func() {
		if err := program.Close(); err != nil {
			t.Error(err)
		}
	})
	notes := goRTTakeNotes()
	var recv, send int
	for _, v := range notes {
		switch v {
		case 1000:
		case 10:
			recv++
		case 20:
			send++
		default:
			t.Errorf("unexpected note %d", v)
		}
	}
	if recv != n || send != n {
		t.Errorf("released %d receivers and %d senders, want %d each", recv, send, n)
	}
	// The program is closed: its goroutines are gone and a call fails.
	if _, err := program.Call("start", 1); err == nil {
		t.Error("Call after Close succeeded")
	}
	if got := runtime.NumGoroutine(); got > before+2 {
		t.Errorf("%d goroutines remain (started from %d)", got, before)
	}
}

// The goroutines that run GO are reused (a burst of GO calls leaves at most
// goMaxIdleWorkers waiting) and all of them are gone after Close.
func TestGoWorkerPool(t *testing.T) {
	program := goRTProgram(t, `
static go_wg group;
[[nyancc::go_abi]] void leaf(int i) { go_wg_done(group); }
[[nyancc::go_abi]] int burst(int n) {
  group = go_wg_make();
  for (int i = 0; i < n; i++) { go_wg_add(group, 1); GO(leaf, i); }
  go_wg_wait(group);
  go_wg_free(group);
  return 0;
}
[[nyancc::go_abi]] int one(void) {
  go_chan c = go_chan_make(1, 0);
  note(1);
  go_chan_free(c);
  return 0;
}
`)
	before := runtime.NumGoroutine()
	for round := 0; round < 3; round++ {
		if _, err := program.Call("burst", 500); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if got := runtime.NumGoroutine(); got > before+goMaxIdleWorkers+4 {
		t.Errorf("%d goroutines after the bursts (%d before): the pool is unbounded", got, before)
	}
	if got := runtime.NumGoroutine(); got < before+1 {
		t.Logf("no idle worker is kept (%d goroutines, %d before)", got, before)
	}
	within(t, 30*time.Second, "Close", func() {
		if err := program.Close(); err != nil {
			t.Error(err)
		}
	})
	if got := runtime.NumGoroutine(); got > before+2 {
		t.Errorf("%d goroutines remain after Close (started from %d)", got, before)
	}
	goRTTakeNotes()
}

// Workers that go idle, are taken by GO and are released by Close race with
// each other: a program that is closed in the middle of bursts of GO calls
// returns from Close, and every goroutine of it is gone.
func TestGoPoolCloseRace(t *testing.T) {
	const source = `
static go_wg group;
[[nyancc::go_abi]] void leaf(int i) { go_wg_done(group); }
[[nyancc::go_abi]] int burst(int n) {
  group = go_wg_make();
  for (int r = 0; r < 20; r++) {
    for (int i = 0; i < n; i++) { go_wg_add(group, 1); GO(leaf, i); }
    go_wg_wait(group);
  }
  go_wg_free(group);
  return 0;
}
`
	before := runtime.NumGoroutine()
	for round := 0; round < 24; round++ {
		program := goRTProgram(t, source)
		closed := make(chan struct{})
		go func() {
			defer close(closed)
			time.Sleep(time.Duration(round*150) * time.Microsecond)
			if err := program.Close(); err != nil {
				t.Error(err)
			}
		}()
		// The call returns normally or reports that the program is closed.
		program.Call("burst", 40)
		within(t, 30*time.Second, "Close", func() { <-closed })
	}
	deadline := time.Now().Add(10 * time.Second)
	for runtime.NumGoroutine() > before+2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := runtime.NumGoroutine(); got > before+2 {
		t.Errorf("%d goroutines remain (started from %d)", got, before)
	}
}

// Handles of a closed program are stale; programs are independent.
func TestGoProgramsAreIndependent(t *testing.T) {
	const source = `
static go_chan c;
[[nyancc::go_abi]] int make(void) { c = go_chan_make(4, 1); return (int)c; }
[[nyancc::go_abi]] int use(void) { int *p = __nyancc_alloca(4); *p = 5; return go_chan_try_send(c, p); }
`
	a := goRTProgram(t, source)
	b := goRTProgram(t, source)
	if _, err := a.Call("make"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Call("make"); err != nil {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := b.Call("use"); err != nil || got != 1 {
		t.Errorf("program b after closing a: %d, %v", got, err)
	}
}

// A goroutine entry must be able to spawn more goroutines, and the work of a
// tree of them adds up (a fan-out with a result channel).
func TestGoSpawnTree(t *testing.T) {
	program := goRTProgram(t, `
static go_chan results;
[[nyancc::go_abi]] void node(int depth, int id) {
  ll *p = __nyancc_alloca(8);
  if (depth == 0) { *p = id; go_chan_send(results, p); return; }
  GO(node, depth - 1, id * 2);
  GO(node, depth - 1, id * 2 + 1);
}
[[nyancc::go_abi]] int run(int depth) {
  results = go_chan_make(8, 0);
  GO(node, depth, 1);
  ll *p = __nyancc_alloca(8);
  ll s = 0;
  for (int i = 0; i < (1 << depth); i++) { go_chan_recv(results, p); s += *p; }
  return (int)s;
}
`)
	const depth = 9
	within(t, 30*time.Second, "run", func() {
		got, err := program.Call("run", depth)
		if err != nil {
			t.Error(err)
			return
		}
		want := 0
		for id := 1 << depth; id < 1<<(depth+1); id++ {
			want += id
		}
		if int(int32(got)) != want {
			t.Errorf("sum of leaves = %d, want %d", int32(got), want)
		}
	})
}

// A call-free loop in a go_abi body is preemptible: another goroutine stops
// it after 50 ms with one P, and a collection that needs it to stop finishes.
func TestGoAsyncPreemption(t *testing.T) {
	program := goRTProgram(t, `
[[nyancc::go_abi]] int spinWhile(volatile int *flag) { int x = 0; while (!*flag) x++; return x != 12345; }
[[nyancc::go_abi]] int spinFor(volatile int *flag) { int x = 0; for (;;) { if (*flag) break; x++; } return x != 12345; }
[[nyancc::go_abi]] int spinDo(volatile int *flag) { int x = 0; do { x++; } while (!*flag); return x != 12345; }
[[nyancc::go_abi]] int spinNested(volatile int *flag) {
  int x = 0;
  for (int i = 0; i < 1000000000 && !*flag; i++) for (int j = 0; j < 1000000000 && !*flag; j++) x++;
  return x != 12345;
}
`)
	old := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(old)
	for _, name := range []string{"spinWhile", "spinFor", "spinDo", "spinNested"} {
		t.Run(name, func(t *testing.T) {
			flag := new(int32)
			finished := make(chan uintptr, 1)
			go func() {
				got, err := program.Call(name, uintptr(unsafePointerValue(flag)))
				if err != nil {
					got = ^uintptr(0)
				}
				finished <- got
			}()
			time.Sleep(50 * time.Millisecond)
			collected := make(chan struct{})
			gcStart := time.Now()
			go func() { runtime.GC(); close(collected) }()
			select {
			case <-collected:
			case <-time.After(20 * time.Second):
				t.Fatal("runtime.GC did not finish: the loop is not preempted")
			}
			t.Logf("runtime.GC took %v with the loop running", time.Since(gcStart))
			released := time.Now()
			atomic.StoreInt32(flag, 1)
			select {
			case got := <-finished:
				t.Logf("the loop returned %v after the flag was set", time.Since(released))
				if got != 1 {
					t.Errorf("%s = %d", name, got)
				}
			case <-time.After(20 * time.Second):
				t.Fatal("the loop did not see the flag")
			}
		})
	}
}

// The blocking and the non-blocking operations are Go runtime calls: a plain
// C function that makes one is a compile error that names the call.
func TestGoRuntimeFromCFunctionRefused(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		want         []string
	}{
		{"send", `int f(go_chan c, void *p) { return go_chan_send(c, p); }`, []string{"go_chan_send", `"f"`, "not a go_abi function"}},
		{"recv", `int f(go_chan c, void *p) { return go_chan_recv(c, p); }`, []string{"go_chan_recv", `"f"`}},
		{"try", `int f(go_chan c, void *p) { return go_chan_try_recv(c, p); }`, []string{"go_chan_try_recv", `"f"`}},
		{"make", `go_chan f(void) { return go_chan_make(4, 1); }`, []string{"go_chan_make", `"f"`}},
		{"spawn", `void w(void) {} void f(void) { GO(w); }`, []string{"go_spawn", `"f"`}},
		{"address", `bool (*p)(go_chan, const void *) = go_chan_send;`, []string{"go_chan_send", "not a go_abi function"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CompileProgramWithSymbols(goABIUnits("#include <nyancc/go.h>\n"+tc.source), defaultSpec(), abiC(), NativeSymbols{})
			wantGoABIError(t, err, tc.want...)
		})
	}
	// The same operations in a go_abi function compile.
	program, err := CompileProgramWithSymbols(goABIUnits("#include <nyancc/go.h>\n[[nyancc::go_abi]] int f(void) { go_chan c = go_chan_make(4, 1); go_chan_free(c); return 0; }"), defaultSpec(), abiC(), NativeSymbols{})
	if err != nil {
		t.Fatal(err)
	}
	program.Close()
	// Names of the runtime are not available to an embedder.
	if _, err := CompileProgramWithSymbols(goABIUnits("int f(void);"), defaultSpec(), abiC(), NativeSymbols{GoFunctions: map[string]any{"go_chan_send": goRTNote}}); err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Errorf("a supplied go_chan_send: %v", err)
	}
}

// -o, -emit-object, -emit-go-system-stack, -emit-go-asm, -emit-syso and the
// freestanding executable carry no Go runtime: a unit that includes the
// header is refused with the reason, even when it uses nothing from it.
func TestGoRuntimeRefusedInOtherOutputs(t *testing.T) {
	skipOnILP32Host(t)
	const source = "#include <nyancc/go.h>\nint f(int x) { return x; }\n"
	spec := defaultSpec()
	words := []string{"<nyancc/go.h> is available only in JIT programs", "<threads.h>"}
	t.Run("emit-object", func(t *testing.T) {
		_, err := EmitObject(goABIUnits(source)[0], spec, abi.C)
		wantGoRuntimeRefused(t, err, append(words, "ELF object")...)
	})
	t.Run("emit-go-system-stack-object", func(t *testing.T) {
		_, err := EmitGoSystemStackObject(goABIUnits(source)[0], spec)
		wantGoRuntimeRefused(t, err, words...)
	})
	t.Run("emit-go-asm", func(t *testing.T) {
		_, _, err := EmitGoAssemblyPackage(goABIUnits(source)[0], spec, "pkg", nil)
		wantGoRuntimeRefused(t, err, append(words, "Go assembly")...)
	})
	t.Run("emit-syso", func(t *testing.T) {
		err := EmitSysoPackage(context.Background(), goABIUnits(source)[0], spec, SysoOptions{Output: t.TempDir(), Package: "native"})
		wantGoRuntimeRefused(t, err, append(words, ".syso")...)
	})
	t.Run("freestanding executable object", func(t *testing.T) {
		_, err := EmitFreestandingExecutableObjectUnits(goABIUnits(source), spec)
		wantGoRuntimeRefused(t, err, words...)
	})
	// A unit without the header is untouched.
	if _, err := EmitObject(goABIUnits("int f(int x) { return x; }")[0], spec, abi.C); err != nil {
		t.Error(err)
	}
}

// wantGoRuntimeRefused checks a refusal: it is positioned in the header, whose
// operation the unit declares, and says why.
func wantGoRuntimeRefused(t *testing.T, err error, words ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("accepted: want an error with %q", words)
	}
	if !strings.HasPrefix(err.Error(), "nyancc/go.h:") {
		t.Errorf("diagnostic is not positioned in the header: %s", err)
	}
	for _, word := range words {
		if !strings.Contains(err.Error(), word) {
			t.Errorf("diagnostic lacks %q: %s", word, err)
		}
	}
}

// A return, break, continue and goto inside a loop of a go_abi body: the loop
// is lowered without an async-safe scope when it cannot leave one, and with
// one when it can; both give C's results.
func TestGoLoopSwitches(t *testing.T) {
	program := goRTProgram(t, `
[[nyancc::go_abi]] int duff(int n) {
  int s = 0, k = n;
  for (int rounds = 0; rounds < 3; rounds++) {
    k = n;
    switch (n % 4) { case 0: do { s++; case 3: s += 2; case 2: s += 3; case 1: s += 5; } while ((k -= 4) > 0); }
  }
  return s;
}
[[nyancc::go_abi]] int nested(int n) {
  int s = 0;
  for (int i = 0; i < n; i++) {
    switch (i % 3) {
    case 0: for (int j = 0; j < 3; j++) { switch (j) { case 1: continue; case 2: s += 100; break; default: s += 1; } } break;
    case 1: s += 10; // fall through
    default: s += 1000; if (i > 7) continue; s += 7;
    }
    s++;
  }
  return s;
}
[[nyancc::go_abi]] int twice(int n) {
  int s = 0;
  while (n-- > 0) { switch (n & 1) { case 0: s += 2; break; case 1: s += 3; } }
  for (int i = 0; i < 5; i++) { switch (i) { case 4: s += 40; break; default: s += i; } }
  return s;
}
`)
	duff := func(n int) int {
		s := 0
		for r := 0; r < 3; r++ {
			k := n
			entry := n % 4 // 0: top of the body; 3, 2, 1: the case labels inside it
			for {
				switch entry {
				case 0:
					s++
					fallthrough
				case 3:
					s += 2
					fallthrough
				case 2:
					s += 3
					fallthrough
				case 1:
					s += 5
				}
				entry = 0
				if k -= 4; k <= 0 {
					break
				}
			}
		}
		return s
	}
	nested := func(n int) int {
		s := 0
		for i := 0; i < n; i++ {
			switch i % 3 {
			case 0:
				for j := 0; j < 3; j++ {
					switch j {
					case 1:
						continue
					case 2:
						s += 100
					default:
						s++
					}
				}
			case 1:
				s += 10
				s += 1000
				if i > 7 {
					continue
				}
				s += 7
			default:
				s += 1000
				if i > 7 {
					continue
				}
				s += 7
			}
			s++
		}
		return s
	}
	twice := func(n int) int {
		s := 0
		for n--; n >= 0; n-- {
			if n&1 == 0 {
				s += 2
			} else {
				s += 3
			}
		}
		for i := 0; i < 5; i++ {
			if i == 4 {
				s += 40
			} else {
				s += i
			}
		}
		return s
	}
	for _, tc := range []struct {
		name string
		f    func(int) int
		args []int
	}{{"duff", duff, []int{0, 4, 8, 12, 1, 2, 3}}, {"nested", nested, []int{0, 1, 5, 12, 30}}, {"twice", twice, []int{0, 1, 2, 9}}} {
		for _, n := range tc.args {
			got, err := program.Call(tc.name, uintptr(n))
			if err != nil {
				t.Fatal(err)
			}
			if int32(got) != int32(tc.f(n)) {
				t.Errorf("%s(%d) = %d, want %d", tc.name, n, int32(got), tc.f(n))
			}
		}
	}
}

func TestGoLoopExits(t *testing.T) {
	program := goRTProgram(t, `
[[nyancc::go_abi]] int withReturn(int n) { for (int i = 0; ; i++) { if (i * i > n) return i; } }
[[nyancc::go_abi]] int withBreak(int n) { int s = 0; for (int i = 0; i < 100; i++) { if (i == n) break; if (i % 2) continue; s += i; } return s; }
[[nyancc::go_abi]] int withGoto(int n) { int s = 0; for (int i = 0; i < 100; i++) { if (i == n) goto out; s += i; } out: return s; }
[[nyancc::go_abi]] int withSwitch(int n) { int s = 0; for (int i = 0; i < n; i++) switch (i % 3) { case 0: s += 1; break; case 1: s += 10; break; default: s += 100; } return s; }
[[nyancc::go_abi]] int nested(int n) { int s = 0; for (int i = 0; i < n; i++) { int j = 0; while (j < i) { if (j == 5) break; s += j++; } do { s++; } while (s % 7); } return s; }
`)
	for _, tc := range []struct {
		name string
		arg  uintptr
		want int32
	}{{"withReturn", 50, 8}, {"withBreak", 10, 20}, {"withGoto", 10, 45}, {"withSwitch", 7, 1*3 + 10*2 + 100*2}, {"nested", 12, -1}} {
		got, err := program.Call(tc.name, tc.arg)
		if err != nil {
			t.Fatal(err)
		}
		if tc.name == "nested" {
			// C semantics, computed here.
			s := 0
			for i := 0; i < 12; i++ {
				j := 0
				for j < i {
					if j == 5 {
						break
					}
					s += j
					j++
				}
				for {
					s++
					if s%7 == 0 {
						break
					}
				}
			}
			tc.want = int32(s)
		}
		if int32(got) != tc.want {
			t.Errorf("%s = %d, want %d", tc.name, int32(got), tc.want)
		}
	}
}

// A call-free loop whose body has a switch (case labels, break out of the
// switch, continue and break of the loop) is preempted too.
func TestGoAsyncPreemptionSwitchLoop(t *testing.T) {
	program := goRTProgram(t, `
[[nyancc::go_abi]] int spinSwitch(volatile int *flag) {
  int x = 0;
  while (!*flag) {
    switch (x & 3) { case 0: x += 1; break; case 1: x += 2; continue; case 2: x += 3; default: x += 4; }
    x &= 0xffff;
  }
  return x == 123456789;
}
`)
	old := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(old)
	flag := new(int32)
	finished := make(chan uintptr, 1)
	go func() {
		got, err := program.Call("spinSwitch", uintptr(unsafePointerValue(flag)))
		if err != nil {
			got = ^uintptr(0)
		}
		finished <- got
	}()
	time.Sleep(50 * time.Millisecond)
	collected := make(chan struct{})
	go func() { runtime.GC(); close(collected) }()
	select {
	case <-collected:
	case <-time.After(20 * time.Second):
		t.Fatal("runtime.GC did not finish: the loop with a switch is not preempted")
	}
	atomic.StoreInt32(flag, 1)
	select {
	case got := <-finished:
		if got != 0 {
			t.Errorf("spinSwitch = %d", got)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the loop did not see the flag")
	}
}
