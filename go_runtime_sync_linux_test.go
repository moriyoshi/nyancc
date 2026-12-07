//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Tests of select, timers, wait groups, mutexes and once of <nyancc/go.h>
// (go_runtime_sync.go): go_abi C code against the same computations in Go.
// Every wait is bounded; a hang is a failure.

func goRTCall(t *testing.T, program *Program, d time.Duration, name string, args ...uintptr) uintptr {
	t.Helper()
	var got uintptr
	within(t, d, name, func() {
		var err error
		if got, err = program.Call(name, args...); err != nil {
			t.Error(err)
		}
	})
	return got
}

// Which case is chosen, the ok flags, the default, closed channels, zero
// handles and sends, with exactly one case ready at a time.
func TestGoSelectBasics(t *testing.T) {
	program := goRTProgram(t, `
static go_chan c[5];
[[nyancc::go_abi]] int basics(void) {
  go_case *cs = __nyancc_alloca(5 * sizeof *cs);
  int *v = __nyancc_alloca(6 * sizeof(int));
  for (int i = 0; i < 5; i++) c[i] = go_chan_make(4, 1);
  for (int i = 0; i < 5; i++) { v[i] = -1; cs[i] = GO_RECV_CASE(c[i], &v[i]); }
  note(go_select(cs, 5, true));                     // nothing ready: default
  v[5] = 77;
  go_chan_try_send(c[3], &v[5]);
  int r = go_select(cs, 5, false);                  // c[3] holds a value
  note(r); note(v[3]); note(cs[3].ok);
  go_chan_close(c[1]);
  r = go_select(cs, 5, false);                      // c[1] is closed and drained
  note(r); note(cs[1].ok); note(v[1]);
  go_chan_close(c[0]); go_chan_close(c[2]); go_chan_close(c[3]); go_chan_close(c[4]);
  // zero handles are never ready, even though the others are closed
  cs[0].chan = 0; cs[1].chan = 0; cs[2].chan = 0; cs[4].chan = 0;
  note(go_select(cs, 5, false));                    // only c[3] is left, closed
  cs[3].chan = 0;
  note(go_select(cs, 5, true));                     // all zero: default
  note(go_select(cs, 0, true));                     // no case: default
  // sends: room, then full
  go_chan s = go_chan_make(4, 1);
  v[0] = 5;
  go_case *one = __nyancc_alloca(sizeof *one);
  *one = GO_SEND_CASE(s, &v[0]);
  note(go_select(one, 1, true)); note(one->ok); note((int)go_chan_len(s));
  note(go_select(one, 1, true)); note(one->ok);     // full: default
  // five cases of both kinds, only the receive of the fourth is ready
  go_chan full = go_chan_make(4, 1), empty = go_chan_make(4, 1), unb = go_chan_make(4, 0);
  v[0] = 1; go_chan_try_send(full, &v[0]);
  cs[0] = GO_SEND_CASE(full, &v[0]);                // full: not ready
  cs[1] = GO_RECV_CASE(empty, &v[1]);
  cs[2] = GO_SEND_CASE(unb, &v[0]);                 // no receiver
  cs[3] = GO_RECV_CASE(full, &v[3]);                // ready
  cs[4] = GO_RECV_CASE(unb, &v[4]);
  v[3] = 0;
  note(go_select(cs, 5, true)); note(v[3]); note(cs[3].ok);
  return 0;
}
[[nyancc::go_abi]] int sizes(int size) {
  unsigned char *a = __nyancc_alloca(size + 1), *b = __nyancc_alloca(size + 1);
  go_chan ch = go_chan_make(size, 1);
  go_case *cs = __nyancc_alloca(2 * sizeof *cs);
  int bad = 0;
  for (int j = 0; j < size; j++) { a[j] = (unsigned char)(j * 13 + 5); b[j] = 0; }
  cs[0] = GO_SEND_CASE(ch, a);
  cs[1] = GO_RECV_CASE(ch, b);
  if (go_select(cs, 2, false) != 0) bad |= 1;      // empty buffer: only the send is ready
  if (go_select(cs, 2, false) != 1) bad |= 2;      // full buffer: only the receive is ready
  if (!cs[1].ok) bad |= 4;
  for (int j = 0; j < size; j++) if (a[j] != b[j]) bad |= 8;
  go_chan_free(ch);
  return bad;
}
`)
	goRTCall(t, program, 30*time.Second, "basics")
	// notes: default; chosen 3, value, ok; chosen 1, ok, untouched;
	// closed c[3]; zero handles default; empty default; send chosen, ok, len;
	// full default, ok 0; mixed: chosen 3, value 1, ok 1.
	want := []int32{-1, 3, 77, 1, 1, 0, -1, 3, -1, -1, 0, 1, 1, -1, 0, 3, 1, 1}
	if got := goRTTakeNotes(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("notes = %v, want %v", got, want)
	}
	for _, size := range []int{0, 1, 2, 3, 4, 5, 8, 9, 100, 4096, 65535} {
		if got := goRTCall(t, program, 30*time.Second, "sizes", uintptr(size)); got != 0 {
			t.Errorf("size %d: bad = %#x", size, got)
		}
	}
}

// Both ready cases are chosen over many runs, as Go's select does; the two
// counts are compared with the same experiment in Go.
func TestGoSelectFairness(t *testing.T) {
	program := goRTProgram(t, `
[[nyancc::go_abi]] int fair(int rounds, int n) {
  go_case *cs = __nyancc_alloca(n * sizeof *cs);
  int *v = __nyancc_alloca(n * sizeof(int));
  int *count = __nyancc_alloca(n * sizeof(int));
  static go_chan c[5];
  for (int i = 0; i < n; i++) { c[i] = go_chan_make(4, 1); cs[i] = GO_RECV_CASE(c[i], &v[i]); count[i] = 0; }
  for (int r = 0; r < rounds; r++) {
    for (int i = 0; i < n; i++) go_chan_try_send(c[i], &v[i]);   // all ready
    int k = go_select(cs, n, false);
    if (k < 0) return -1;
    count[k]++;
    for (int i = 0; i < n; i++) if (i != k) go_chan_try_recv(c[i], &v[i]);   // empty again
  }
  int lo = rounds;
  for (int i = 0; i < n; i++) if (count[i] < lo) lo = count[i];
  return lo;
}
`)
	for _, n := range []int{2, 3, 5} {
		const rounds = 5000
		got := int(int32(goRTCall(t, program, 60*time.Second, "fair", rounds, uintptr(n))))
		// A uniform choice puts rounds/n in each; the smallest count of a fair
		// select stays above 70% of it with overwhelming probability.
		if min := rounds / n * 7 / 10; got < min {
			t.Errorf("%d cases: the least chosen was picked %d of %d times, want at least %d", n, got, rounds, min)
		}
		// The reference: Go's select over the same channels.
		chans := make([]chan int, n)
		for i := range chans {
			chans[i] = make(chan int, 1)
		}
		counts := make([]int, n)
		for r := 0; r < rounds; r++ {
			for _, c := range chans {
				select {
				case c <- 1:
				default:
				}
			}
			k := -1
			switch n {
			case 2:
				select {
				case <-chans[0]:
					k = 0
				case <-chans[1]:
					k = 1
				}
			case 3:
				select {
				case <-chans[0]:
					k = 0
				case <-chans[1]:
					k = 1
				case <-chans[2]:
					k = 2
				}
			default:
				select {
				case <-chans[0]:
					k = 0
				case <-chans[1]:
					k = 1
				case <-chans[2]:
					k = 2
				case <-chans[3]:
					k = 3
				case <-chans[4]:
					k = 4
				}
			}
			counts[k]++
			for _, c := range chans {
				select {
				case <-c:
				default:
				}
			}
		}
		lo := rounds
		for _, c := range counts {
			lo = min(lo, c)
		}
		t.Logf("n=%d: least chosen: C %d, Go %d (of %d)", n, got, lo, rounds)
	}
}

// A fan-in over four channels with zero-handle retirement, against the sum
// and the per-producer order computed in Go.
func TestGoSelectFanIn(t *testing.T) {
	program := goRTProgram(t, `
static go_chan ch[4];
[[nyancc::go_abi]] void producer(int id, int n) {
  ll *p = __nyancc_alloca(8);
  for (int i = 1; i <= n; i++) { *p = (ll)id * 1000000 + i; if (!go_chan_send(ch[id], p)) return; }
  go_chan_close(ch[id]);
}
[[nyancc::go_abi]] int fanin(int n, int cap) {
  go_case *cs = __nyancc_alloca(4 * sizeof *cs);
  ll *v = __nyancc_alloca(4 * sizeof(ll));
  ll *last = __nyancc_alloca(4 * sizeof(ll));
  for (int i = 0; i < 4; i++) { ch[i] = go_chan_make(8, cap); cs[i] = GO_RECV_CASE(ch[i], &v[i]); last[i] = (ll)i * 1000000; }
  for (int i = 0; i < 4; i++) GO(producer, i, n * (i + 1));
  int open = 4;
  ll sum = 0, bad = 0;
  while (open > 0) {
    int r = go_select(cs, 4, false);
    if (r < 0) return -1;
    if (cs[r].ok) { sum = (sum + v[r]) % 1000000007; if (v[r] != last[r] + 1) bad++; last[r] = v[r]; }
    else { cs[r].chan = 0; open--; }
  }
  return bad ? -2 : (int)sum;
}
`)
	for _, capacity := range []int{0, 1, 8} {
		for _, procs := range []int{1, 4} {
			old := runtime.GOMAXPROCS(procs)
			const n = 2000
			var want int64
			for id := 0; id < 4; id++ {
				for i := 1; i <= n*(id+1); i++ {
					want = (want + int64(id)*1000000 + int64(i)) % 1000000007
				}
			}
			got := int64(int32(goRTCall(t, program, 60*time.Second, "fanin", n, uintptr(capacity))))
			runtime.GOMAXPROCS(old)
			if got != want {
				t.Errorf("cap %d procs %d: fan-in = %d, want %d", capacity, procs, got, want)
			}
		}
	}
}

// A timeout around a channel that is never ready, a ready channel that wins
// over a pending timer, and a tick.
func TestGoSelectTimers(t *testing.T) {
	program := goRTProgram(t, `
[[nyancc::go_abi]] int timeout(int ms) {
  ll t0 = go_now_ns();
  go_chan never = go_chan_make(8, 0), t = go_after((ll)ms * 1000000);
  ll *v = __nyancc_alloca(16);
  go_case *cs = __nyancc_alloca(2 * sizeof *cs);
  cs[0] = GO_RECV_CASE(never, &v[0]);
  cs[1] = GO_RECV_CASE(t, &v[1]);
  int r = go_select(cs, 2, false);
  ll dt = go_now_ns() - t0;
  note(r); note(cs[1].ok); note(dt >= (ll)ms * 1000000); note(v[1] >= t0 + (ll)ms * 1000000);
  go_chan_free(t); go_chan_free(never);
  return 0;
}
[[nyancc::go_abi]] int ready(void) {
  go_chan c = go_chan_make(8, 1), t = go_after(3600ll * 1000000000);
  ll *v = __nyancc_alloca(16);
  v[0] = 9; go_chan_try_send(c, &v[0]);
  go_case *cs = __nyancc_alloca(2 * sizeof *cs);
  cs[0] = GO_RECV_CASE(t, &v[1]);
  cs[1] = GO_RECV_CASE(c, &v[2]);
  note(go_select(cs, 2, false)); note((int)v[2]);
  note(go_timer_stop(t));                    // pending: stopped
  note(go_timer_stop(t));                    // already stopped
  go_chan_free(t);
  return 0;
}
[[nyancc::go_abi]] int ticks(int period_ms, int count) {
  go_chan k = go_tick((ll)period_ms * 1000000);
  ll *v = __nyancc_alloca(8);
  ll t0 = go_now_ns(), prev = 0;
  int bad = 0;
  for (int i = 1; i <= count; i++) {
    if (!go_chan_recv(k, v)) return -1;
    if (*v < t0 + (ll)i * period_ms * 1000000 - 1000000) bad |= 1;     // fixed rate: tick i is not before i periods
    if (*v < prev) bad |= 2;
    prev = *v;
  }
  ll elapsed = go_now_ns() - t0;
  note(go_timer_stop(k));
  note(go_timer_stop(k));
  go_sleep_ns(3ll * period_ms * 1000000);
  int stray = 0;
  while (go_chan_try_recv(k, v) == 1) stray++;          // at most the tick that was already buffered
  note(stray <= 1);
  go_sleep_ns(3ll * period_ms * 1000000);
  note(go_chan_try_recv(k, v));
  go_chan_free(k);
  return bad | (elapsed < (ll)count * period_ms * 1000000 - 1000000 ? 4 : 0);
}
[[nyancc::go_abi]] int after_fired(void) {
  go_chan t = go_after(1000000);
  ll *v = __nyancc_alloca(8);
  go_sleep_ns(20000000);
  note(go_timer_stop(t));                   // fired: not pending
  note(go_chan_recv(t, v));                 // the element is there
  go_chan_free(t);
  return 0;
}
`)
	goRTCall(t, program, 30*time.Second, "timeout", 20)
	if got, want := fmt.Sprint(goRTTakeNotes()), "[1 1 1 1]"; got != want {
		t.Errorf("timeout notes %s, want %s", got, want)
	}
	goRTCall(t, program, 30*time.Second, "ready")
	if got, want := fmt.Sprint(goRTTakeNotes()), "[1 9 1 0]"; got != want {
		t.Errorf("ready notes %s, want %s", got, want)
	}
	if got := goRTCall(t, program, 30*time.Second, "ticks", 5, 6); got != 0 {
		t.Errorf("ticks = %#x", got)
	}
	if got, want := fmt.Sprint(goRTTakeNotes()), "[1 0 1 0]"; got != want {
		t.Errorf("tick notes %s, want %s", got, want)
	}
	goRTCall(t, program, 30*time.Second, "after_fired")
	if got, want := fmt.Sprint(goRTTakeNotes()), "[0 1]"; got != want {
		t.Errorf("after_fired notes %s, want %s", got, want)
	}
}

// Sleeping takes at least as long as asked, by C's clock and by Go's.
func TestGoSleep(t *testing.T) {
	program := goRTProgram(t, `
[[nyancc::go_abi]] int sleeps(int us) {
  ll ns = (ll)us * 1000;
  ll t0 = go_now_ns();
  int ok = go_sleep_ns(ns);
  ll dt = go_now_ns() - t0;
  return ok && dt >= ns ? 0 : 1;
}
[[nyancc::go_abi]] int zero(void) { return go_sleep_ns(0) && go_sleep_ns(-5) ? 0 : 1; }
`)
	for _, us := range []int64{1, 100, 1000, 15000, 50000} {
		ns := us * 1000
		start := time.Now()
		if got := goRTCall(t, program, 30*time.Second, "sleeps", uintptr(us)); got != 0 {
			t.Errorf("sleep %d ns: C saw a shorter sleep or a false", ns)
		}
		if d := time.Since(start); d < time.Duration(ns) {
			t.Errorf("sleep %d ns took %v by Go's clock", ns, d)
		}
	}
	if got := goRTCall(t, program, 5*time.Second, "zero"); got != 0 {
		t.Error("go_sleep_ns(0) did not return true at once")
	}
}

// Timers leave no goroutine and no timer behind: freed ones, stopped ones and
// the ones that Close finds.
func TestGoTimersLeaveNothing(t *testing.T) {
	program := goRTProgram(t, `
[[nyancc::go_abi]] int churn(int n) {
  for (int i = 0; i < n; i++) {
    go_chan a = go_after(3600ll * 1000000000), k = go_tick(1000000000);
    if (i % 3 == 0) go_timer_stop(a);
    go_chan_free(a); go_chan_free(k);
  }
  return 0;
}
[[nyancc::go_abi]] int leave_some(int n) {
  for (int i = 0; i < n; i++) { go_after(20000000 + i); go_tick(5000000 + i); }
  return 0;
}
`)
	runtime.GC()
	before := runtime.NumGoroutine()
	goRTCall(t, program, 30*time.Second, "churn", 20000)
	time.Sleep(50 * time.Millisecond)
	if got := runtime.NumGoroutine(); got > before+1 {
		t.Errorf("%d goroutines after churn, %d before", got, before)
	}
	goRTCall(t, program, 30*time.Second, "leave_some", 200)
	if err := program.Close(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond) // the timers would have fired by now
	if got := runtime.NumGoroutine(); got > before+1 {
		t.Errorf("%d goroutines after Close, %d before", got, before)
	}
}

// 1,000 goroutines through a wait group, and the group used again.
func TestGoWaitGroup(t *testing.T) {
	program := goRTProgram(t, `
static go_wg wg;
static go_mutex mu;
static long sum;
[[nyancc::go_abi]] void worker(int id) {
  go_mutex_lock(mu);
  sum += id;
  go_mutex_unlock(mu);
  go_wg_done(wg);
}
[[nyancc::go_abi]] long round(int n) {
  sum = 0;
  go_wg_add(wg, n);
  for (int i = 0; i < n; i++) GO(worker, i);
  if (!go_wg_wait(wg)) return -1;
  return sum;
}
[[nyancc::go_abi]] int setup(void) { wg = go_wg_make(); mu = go_mutex_make(); return 0; }
[[nyancc::go_abi]] int teardown(void) { go_wg_free(wg); go_mutex_free(mu); return 0; }
`)
	goRTCall(t, program, 30*time.Second, "setup")
	for _, procs := range []int{1, 8} {
		old := runtime.GOMAXPROCS(procs)
		for _, n := range []int{1, 1000, 1000} {
			var want int64
			var wg sync.WaitGroup
			var mu sync.Mutex
			for i := 0; i < n; i++ {
				wg.Add(1)
				go func() { mu.Lock(); want += int64(i); mu.Unlock(); wg.Done() }()
			}
			wg.Wait()
			if got := int64(int32(goRTCall(t, program, 60*time.Second, "round", uintptr(n)))); got != want {
				t.Errorf("procs %d n %d: sum = %d, want %d", procs, n, got, want)
			}
		}
		runtime.GOMAXPROCS(old)
	}
	goRTCall(t, program, 30*time.Second, "teardown")
}

// A counter that is incremented in C under a mutex, from many goroutines, with
// a yield inside the critical section so that a broken lock loses updates.
func TestGoMutexCounter(t *testing.T) {
	program := goRTProgram(t, `
static go_mutex mu;
static go_wg wg;
static long counter, fast;
[[nyancc::go_abi]] void worker(int n, int yield) {
  for (int i = 0; i < n; i++) {
    if (!go_mutex_lock(mu)) return;
    long t = counter;
    if (yield && i % 8 == 0) go_yield();
    counter = t + 1;
    go_mutex_unlock(mu);
  }
  go_wg_done(wg);
}
[[nyancc::go_abi]] long run(int workers, int n, int yield) {
  mu = go_mutex_make(); wg = go_wg_make();
  counter = 0;
  go_wg_add(wg, workers);
  for (int i = 0; i < workers; i++) GO(worker, n, yield);
  go_wg_wait(wg);
  long r = counter;
  go_mutex_free(mu); go_wg_free(wg);
  return r;
}
[[nyancc::go_abi]] int trylock(void) {
  go_mutex m = go_mutex_make();
  note(go_mutex_trylock(m)); note(go_mutex_trylock(m));
  go_mutex_unlock(m);
  note(go_mutex_trylock(m));
  go_mutex_unlock(m);
  note(go_mutex_lock(m));          // lock, unlock by another "owner" is the same: no owner
  go_mutex_unlock(m);
  go_mutex_free(m);
  return 0;
}
`)
	for _, procs := range []int{1, 4} {
		old := runtime.GOMAXPROCS(procs)
		for _, tc := range []struct{ workers, n, yield int }{{8, 20000, 0}, {8, 400, 1}, {64, 100, 1}} {
			if got, want := int(int32(goRTCall(t, program, 60*time.Second, "run", uintptr(tc.workers), uintptr(tc.n), uintptr(tc.yield)))), tc.workers*tc.n; got != want {
				t.Errorf("procs %d %+v: counter = %d, want %d", procs, tc, got, want)
			}
		}
		runtime.GOMAXPROCS(old)
	}
	goRTCall(t, program, 30*time.Second, "trylock")
	if got, want := fmt.Sprint(goRTTakeNotes()), "[1 0 1 1]"; got != want {
		t.Errorf("trylock notes %s, want %s", got, want)
	}
}

// 100 goroutines race to initialize: the initializer runs once and every
// caller sees its result when begin returns.
func TestGoOnce(t *testing.T) {
	program := goRTProgram(t, `
static go_once o;
static go_wg wg;
static int inits, value, bad;
[[nyancc::go_abi]] void caller(int id) {
  int r = go_once_begin(o);
  if (r == 1) { inits++; go_yield(); go_sleep_ns(2000000); value = 42; go_once_end(o); }
  else if (r == 0) { if (value != 42) bad++; }
  else bad += 100;
  go_wg_done(wg);
}
[[nyancc::go_abi]] int run(int n) {
  o = go_once_make(); wg = go_wg_make();
  inits = 0; value = 0; bad = 0;
  go_wg_add(wg, n);
  for (int i = 0; i < n; i++) GO(caller, i);
  go_wg_wait(wg);
  int r = inits * 1000 + bad;
  note(go_once_begin(o));      // long done
  go_once_free(o); go_wg_free(wg);
  return r;
}
`)
	for _, procs := range []int{1, 8} {
		old := runtime.GOMAXPROCS(procs)
		if got := goRTCall(t, program, 30*time.Second, "run", 100); got != 1000 {
			t.Errorf("procs %d: inits*1000+bad = %d, want 1000", procs, got)
		}
		runtime.GOMAXPROCS(old)
	}
	if got, want := fmt.Sprint(goRTTakeNotes()), "[0 0]"; got != want {
		t.Errorf("notes %s, want %s", got, want)
	}
}

// Program.Close with goroutines blocked in select, wait, lock, sleep, once
// and a timer receive: every one returns false (or -2, -1) and Close is quick.
func TestGoCloseReleasesSyncBlocked(t *testing.T) {
	program := goRTProgram(t, `
static go_chan never, never2;
static go_wg wg;
static go_mutex held;
static go_once once;
[[nyancc::go_abi]] void selecting(int id) {
  ll *p = __nyancc_alloca(8);
  go_case *cs = __nyancc_alloca(2 * sizeof *cs);
  cs[0] = GO_RECV_CASE(never, p); cs[1] = GO_SEND_CASE(never2, p);
  note(1000);
  note(go_select(cs, 2, false) == GO_SELECT_CLOSING ? 10 : 11);
}
[[nyancc::go_abi]] void selectNone(int id) {
  note(1000);
  note(go_select(0, 0, false) == GO_SELECT_CLOSING ? 20 : 21);
}
[[nyancc::go_abi]] void waiting(int id) { note(1000); note(!go_wg_wait(wg) && go_shutdown() ? 30 : 31); }
[[nyancc::go_abi]] void locking(int id) { note(1000); note(!go_mutex_lock(held) && go_shutdown() ? 40 : 41); }
[[nyancc::go_abi]] void sleeping(int id) {
  note(1000);
  ll t0 = go_now_ns();
  int ok = go_sleep_ns(3600ll * 1000000000);
  note(!ok && go_now_ns() - t0 < 60ll * 1000000000 ? 50 : 51);
}
[[nyancc::go_abi]] void oncing(int id) { note(1000); note(go_once_begin(once) == -1 ? 60 : 61); }
[[nyancc::go_abi]] void timing(int id) {
  ll *p = __nyancc_alloca(8);
  go_chan t = go_after(3600ll * 1000000000);
  note(1000);
  note(!go_chan_recv(t, p) && go_shutdown() ? 70 : 71);
}
[[nyancc::go_abi]] int start(int n) {
  never = go_chan_make(8, 0); never2 = go_chan_make(8, 0);
  wg = go_wg_make(); go_wg_add(wg, 1);
  held = go_mutex_make(); go_mutex_lock(held);
  once = go_once_make(); go_once_begin(once);       // never ended
  for (int i = 0; i < n; i++) { GO(selecting, i); GO(selectNone, i); GO(waiting, i); GO(locking, i); GO(sleeping, i); GO(oncing, i); GO(timing, i); }
  return 0;
}
`)
	const n = 10
	if _, err := program.Call("start", n); err != nil {
		t.Fatal(err)
	}
	started := func() int {
		goRTNotes.Lock()
		defer goRTNotes.Unlock()
		return len(goRTNotes.values)
	}
	deadline := time.Now().Add(20 * time.Second)
	for started() < 7*n && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := started(); got < 7*n {
		t.Fatalf("only %d goroutines started", got)
	}
	time.Sleep(50 * time.Millisecond)
	begin := time.Now()
	within(t, 30*time.Second, "Close", func() {
		if err := program.Close(); err != nil {
			t.Error(err)
		}
	})
	t.Logf("Close took %v with %d goroutines blocked", time.Since(begin), 7*n)
	counts := map[int32]int{}
	for _, v := range goRTTakeNotes() {
		counts[v]++
	}
	for _, code := range []int32{10, 20, 30, 40, 50, 60, 70} {
		if counts[code] != n {
			t.Errorf("code %d: %d goroutines, want %d (all notes %v)", code, counts[code], n, counts)
		}
	}
}

// Misuse is fatal with a message that says what it was.
func TestGoSyncFatal(t *testing.T) {
	program := goRTProgram(t, `
[[nyancc::go_abi]] int negative(void) { go_wg w = go_wg_make(); go_wg_add(w, 1); go_wg_add(w, -2); return 0; }
[[nyancc::go_abi]] int doneAtZero(void) { go_wg w = go_wg_make(); go_wg_done(w); return 0; }
[[nyancc::go_abi]] int unlockFree(void) { go_mutex m = go_mutex_make(); go_mutex_unlock(m); return 0; }
[[nyancc::go_abi]] int unlockTwice(void) { go_mutex m = go_mutex_make(); go_mutex_lock(m); go_mutex_unlock(m); go_mutex_unlock(m); return 0; }
[[nyancc::go_abi]] int endFirst(void) { go_once o = go_once_make(); go_once_end(o); return 0; }
[[nyancc::go_abi]] int endTwice(void) { go_once o = go_once_make(); go_once_begin(o); go_once_end(o); go_once_end(o); return 0; }
[[nyancc::go_abi]] int staleWG(void) { go_wg w = go_wg_make(); go_wg_free(w); go_wg_done(w); return 0; }
[[nyancc::go_abi]] int staleMutex(void) { go_mutex m = go_mutex_make(); go_mutex_free(m); go_mutex_lock(m); return 0; }
[[nyancc::go_abi]] int freeTwice(void) { go_once o = go_once_make(); go_once_free(o); go_once_free(o); return 0; }
[[nyancc::go_abi]] int wrongKind(void) { go_mutex m = go_mutex_make(); go_wg_add(m, 1); return 0; }
[[nyancc::go_abi]] int chanAsWG(void) { go_chan c = go_chan_make(1, 1); go_wg_wait(c); return 0; }
[[nyancc::go_abi]] int wgAsChan(void) { go_wg w = go_wg_make(); char *p = __nyancc_alloca(1); go_chan_try_send(w, p); return 0; }
[[nyancc::go_abi]] int staleSelect(void) {
  go_case *cs = __nyancc_alloca(2 * sizeof *cs); char *p = __nyancc_alloca(1);
  go_chan a = go_chan_make(1, 1), b = go_chan_make(1, 1);
  go_chan_free(b);
  cs[0] = GO_RECV_CASE(a, p); cs[1] = GO_RECV_CASE(b, p);
  return go_select(cs, 2, true);
}
[[nyancc::go_abi]] int inventedSelect(void) {
  go_case *cs = __nyancc_alloca(sizeof *cs); char *p = __nyancc_alloca(1);
  cs[0] = GO_RECV_CASE(98765, p);
  return go_select(cs, 1, true);
}
[[nyancc::go_abi]] int badKind(void) {
  go_case *cs = __nyancc_alloca(sizeof *cs); char *p = __nyancc_alloca(1);
  go_chan a = go_chan_make(1, 1);
  cs[0] = GO_RECV_CASE(a, p); cs[0].kind = 7;
  return go_select(cs, 1, true);
}
[[nyancc::go_abi]] int nullElem(void) {
  go_case *cs = __nyancc_alloca(sizeof *cs);
  go_chan a = go_chan_make(4, 1);
  cs[0] = GO_RECV_CASE(a, 0);
  return go_select(cs, 1, true);
}
[[nyancc::go_abi]] int nullCases(void) { return go_select(0, 3, true); }
[[nyancc::go_abi]] int tooMany(void) { return go_select((go_case *)8, 70000, true); }
[[nyancc::go_abi]] int sendClosedSelect(void) {
  go_case *cs = __nyancc_alloca(sizeof *cs); char *p = __nyancc_alloca(1);
  go_chan a = go_chan_make(1, 1);
  go_chan_close(a);
  cs[0] = GO_SEND_CASE(a, p);
  return go_select(cs, 1, true);
}
[[nyancc::go_abi]] int stopNonTimer(void) { go_chan c = go_chan_make(8, 1); go_timer_stop(c); return 0; }
[[nyancc::go_abi]] int tickZero(void) { go_tick(0); return 0; }
[[nyancc::go_abi]] int tickNegative(void) { go_tick(-3); return 0; }
`)
	for _, tc := range []struct{ name, want string }{
		{"negative", "negative wait group counter"},
		{"doneAtZero", "negative wait group counter"},
		{"unlockFree", "unlock of unlocked mutex"},
		{"unlockTwice", "unlock of unlocked mutex"},
		{"endFirst", "no initializer is running"},
		{"endTwice", "no initializer is running"},
		{"staleWG", "invalid channel handle"},
		{"staleMutex", "invalid channel handle"},
		{"freeTwice", "invalid channel handle"},
		{"wrongKind", "is a mutex, not a wait group"},
		{"chanAsWG", "is a channel, not a wait group"},
		{"wgAsChan", "is a wait group, not a channel"},
		{"staleSelect", "invalid channel handle"},
		{"inventedSelect", "invalid channel handle"},
		{"badKind", "kind 7"},
		{"nullElem", "null element pointer"},
		{"nullCases", "cases pointer is null"},
		{"tooMany", "70000 cases"},
		{"sendClosedSelect", "send on closed channel"},
		{"stopNonTimer", "not a timer channel"},
		{"tickZero", "not positive"},
		{"tickNegative", "not positive"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if msg := panics(func() { program.Call(tc.name) }); !strings.Contains(msg, tc.want) {
				t.Errorf("panic = %q, want %q", msg, tc.want)
			}
		})
	}
}

// Every operation that is new is a Go runtime call: a plain C function that
// makes one is a compile error that names it.
func TestGoSyncFromCFunctionRefused(t *testing.T) {
	for _, tc := range []struct{ name, source, op string }{
		{"select", `int f(go_case *c) { return go_select(c, 1, false); }`, "go_select"},
		{"sleep", `void f(void) { go_sleep_ns(5); }`, "go_sleep_ns"},
		{"yield", `void f(void) { go_yield(); }`, "go_yield"},
		{"now", `long long f(void) { return go_now_ns(); }`, "go_now_ns"},
		{"after", `go_chan f(void) { return go_after(5); }`, "go_after"},
		{"tick", `go_chan f(void) { return go_tick(5); }`, "go_tick"},
		{"timer_stop", `void f(go_chan c) { go_timer_stop(c); }`, "go_timer_stop"},
		{"wg_make", `go_wg f(void) { return go_wg_make(); }`, "go_wg_make"},
		{"wg_add", `void f(go_wg w) { go_wg_add(w, 1); }`, "go_wg_add"},
		{"wg_done", `void f(go_wg w) { go_wg_done(w); }`, "go_wg_done"},
		{"wg_wait", `int f(go_wg w) { return go_wg_wait(w); }`, "go_wg_wait"},
		{"wg_free", `void f(go_wg w) { go_wg_free(w); }`, "go_wg_free"},
		{"mutex_make", `go_mutex f(void) { return go_mutex_make(); }`, "go_mutex_make"},
		{"mutex_lock", `int f(go_mutex m) { return go_mutex_lock(m); }`, "go_mutex_lock"},
		{"mutex_trylock", `int f(go_mutex m) { return go_mutex_trylock(m); }`, "go_mutex_trylock"},
		{"mutex_unlock", `void f(go_mutex m) { go_mutex_unlock(m); }`, "go_mutex_unlock"},
		{"mutex_free", `void f(go_mutex m) { go_mutex_free(m); }`, "go_mutex_free"},
		{"once_make", `go_once f(void) { return go_once_make(); }`, "go_once_make"},
		{"once_begin", `int f(go_once o) { return go_once_begin(o); }`, "go_once_begin"},
		{"once_end", `void f(go_once o) { go_once_end(o); }`, "go_once_end"},
		{"once_free", `void f(go_once o) { go_once_free(o); }`, "go_once_free"},
		{"address", `int (*p)(go_wg) = (int (*)(go_wg))go_wg_wait;`, "go_wg_wait"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CompileProgramWithSymbols(goABIUnits("#include <nyancc/go.h>\n"+tc.source), defaultSpec(), abiC(), NativeSymbols{})
			wantGoABIError(t, err, tc.op, "not a go_abi function")
		})
	}
	// The runtime's names are not available to an embedder.
	for _, name := range []string{"__nyancc_go_select", "go_wg_wait", "go_mutex_lock", "go_once_begin", "__nyancc_go_sleep_ns", "__nyancc_go_after", "go_yield", "go_now_ns"} {
		if _, err := CompileProgramWithSymbols(goABIUnits("int f(void);"), defaultSpec(), abiC(), NativeSymbols{GoFunctions: map[string]any{name: goRTNote}}); err == nil || !strings.Contains(err.Error(), "reserved") {
			t.Errorf("a supplied %s: %v", name, err)
		}
	}
}

// The new operations are refused with the rest of the header in the outputs
// that carry no Go runtime.
func TestGoSyncRefusedInOtherOutputs(t *testing.T) {
	skipOnILP32Host(t)
	for _, source := range []string{
		"#include <nyancc/go.h>\nint f(go_case *c) { return go_select(c, 1, true); }\n",
		"#include <nyancc/go.h>\n[[nyancc::go_abi]] int f(go_wg w) { return go_wg_wait(w); }\n",
		"#include <nyancc/go.h>\n[[nyancc::go_abi]] int f(go_mutex m) { return go_mutex_lock(m); }\n",
	} {
		_, err := EmitObject(goABIUnits(source)[0], defaultSpec(), abiC())
		wantGoRuntimeRefused(t, err, "<nyancc/go.h> is available only in JIT programs", "ELF object")
		_, _, err = EmitGoAssemblyPackage(goABIUnits(source)[0], defaultSpec(), "pkg", nil)
		wantGoRuntimeRefused(t, err, "<nyancc/go.h> is available only in JIT programs", "Go assembly")
	}
}

// Select, mutex, wait group and timer traffic while the collector runs and a
// call-free loop spins, with stacks that grow while goroutines are parked.
func TestGoSyncGCAndPreemption(t *testing.T) {
	program := goRTProgram(t, `
static go_chan ping[4], pong[4];
static go_mutex mu;
static go_wg wg;
static long counter;
static int deepsum(int n) { return n == 0 ? 0 : n + deepsum(n - 1); }
[[nyancc::go_abi]] int deep(int n) { return n == 0 ? 0 : n + deep(n - 1); }
[[nyancc::go_abi]] int spin(volatile int *flag) { int x = 0; while (!*flag) x++; return x != 12345; }
[[nyancc::go_abi]] void echo(int id, int rounds) {
  ll *v = __nyancc_alloca(8);
  go_case *cs = __nyancc_alloca(2 * sizeof *cs);
  go_chan t = go_after(3600ll * 1000000000);
  cs[0] = GO_RECV_CASE(ping[id], v);
  cs[1] = GO_RECV_CASE(t, v);
  for (int i = 0; i < rounds; i++) {
    if (go_select(cs, 2, false) != 0) break;
    *v += deep(i % 150);                       // the stack grows while others are parked
    go_mutex_lock(mu); counter++; go_mutex_unlock(mu);
    if (!go_chan_send(pong[id], v)) break;
  }
  go_chan_free(t);
  go_wg_done(wg);
}
[[nyancc::go_abi]] int drive(int rounds) {
  mu = go_mutex_make(); wg = go_wg_make();
  for (int i = 0; i < 4; i++) { ping[i] = go_chan_make(8, 0); pong[i] = go_chan_make(8, 0); }
  go_wg_add(wg, 4);
  for (int i = 0; i < 4; i++) GO(echo, i, rounds);
  ll *v = __nyancc_alloca(8);
  ll sum = 0;
  for (int r = 0; r < rounds; r++)
    for (int i = 0; i < 4; i++) { *v = r; go_chan_send(ping[i], v); go_chan_recv(pong[i], v); sum += *v; }
  go_wg_wait(wg);
  return (int)(sum % 1000003 * 1000 + counter % 1000);
}
`)
	old := runtime.GOMAXPROCS(2)
	defer runtime.GOMAXPROCS(old)
	flag := new(int32)
	spun := make(chan uintptr, 1)
	go func() {
		got, err := program.Call("spin", uintptr(unsafePointerValue(flag)))
		if err != nil {
			got = ^uintptr(0)
		}
		spun <- got
	}()
	stop := make(chan struct{})
	var collections atomic.Int32
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
				runtime.GC()
				collections.Add(1)
			}
		}
	}()
	const rounds = 20000
	for collections.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	during := collections.Load()
	got := int32(goRTCall(t, program, 120*time.Second, "drive", rounds))
	close(stop)
	atomic.StoreInt32(flag, 1)
	select {
	case v := <-spun:
		if v != 1 {
			t.Errorf("spin = %d", v)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the spinning loop did not stop")
	}
	var sum int64
	for r := 0; r < rounds; r++ {
		d := int64(r % 150)
		sum += 4 * (int64(r) + d*(d+1)/2)
	}
	if want := int32(sum%1000003*1000 + int64(4*rounds)%1000); got != want {
		t.Errorf("drive = %d, want %d", got, want)
	}
	if collections.Load() == during {
		t.Error("no collection ran during the traffic")
	}
	t.Logf("%d collections during the run", collections.Load())
}
