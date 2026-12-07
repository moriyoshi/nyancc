//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"github.com/moriyoshi/nyanjit/backend/execution"
)

// Tests of the host API (go_host.go) against C code of a JIT program: Go
// and C goroutines share channels, wait groups and mutexes by handle. Every
// wait is bounded.

const goHostC = `
struct rec { int a; float b; long long c; };

[[nyancc::go_abi]] long sum_recv(go_chan ch, int size, int n) {
  unsigned char *p = __nyancc_alloca(size + 1);
  long s = 0;
  for (int i = 0; i < n; i++) {
    if (!go_chan_recv(ch, p)) return -1;
    for (int j = 0; j < size; j++) s += p[j];
  }
  return s;
}
[[nyancc::go_abi]] int send_pattern(go_chan ch, int size, int n, int seed) {
  unsigned char *p = __nyancc_alloca(size + 1);
  for (int i = 0; i < n; i++) {
    for (int j = 0; j < size; j++) p[j] = (unsigned char)(seed + i * 31 + j * 7);
    if (!go_chan_send(ch, p)) return -1;
  }
  return n;
}
[[nyancc::go_abi]] int rec_double(go_chan in, go_chan out, int n) {
  struct rec *r = __nyancc_alloca(sizeof *r);
  for (int i = 0; i < n; i++) {
    if (!go_chan_recv(in, r)) return -1;
    r->a *= 2; r->b *= 2; r->c *= 2;
    if (!go_chan_send(out, r)) return -2;
  }
  return n;
}
[[nyancc::go_abi]] int count_until_closed(go_chan ch, int size) {
  char *p = __nyancc_alloca(size + 1);
  int n = 0;
  while (go_chan_recv(ch, p)) n++;
  return go_shutdown() ? -1 : n;
}
[[nyancc::go_abi]] int fill_close(go_chan ch, int n) {
  int *p = __nyancc_alloca(4);
  for (int i = 0; i < n; i++) { *p = i * 3; if (!go_chan_send(ch, p)) return -1; }
  go_chan_close(ch);
  return n;
}
[[nyancc::go_abi]] long select2(go_chan a, go_chan b) {
  go_case *cs = __nyancc_alloca(2 * sizeof *cs);
  int *x = __nyancc_alloca(4);
  long long *y = __nyancc_alloca(8);
  long sa = 0, sb = 0;
  cs[0] = GO_RECV_CASE(a, x);
  cs[1] = GO_RECV_CASE(b, y);
  int open = 2;
  while (open) {
    int k = go_select(cs, 2, false);
    if (k < 0) return -1;
    if (!cs[k].ok) { cs[k].chan = 0; open--; continue; }
    if (k == 0) sa += *x; else sb += (long)*y;
  }
  return sa * 10000 + sb;
}
[[nyancc::go_abi]] void feed(go_chan c, int n, int base) {
  int *p = __nyancc_alloca(4);
  for (int i = 0; i < n; i++) { *p = base + i; if (!go_chan_send(c, p)) return; }
  go_chan_close(c);
}
static go_chan ca, cb;
[[nyancc::go_abi]] unsigned long make_two(int n) {
  ca = go_chan_make(4, 0);
  cb = go_chan_make(4, 2);
  GO(feed, ca, n, 0);
  GO(feed, cb, n, 1000);
  return ca;
}
[[nyancc::go_abi]] unsigned long second(void) { return cb; }

static long counter;
static go_mutex counter_mu;
[[nyancc::go_abi]] void bump(go_wg wg, go_chan gate, go_mutex mu) {
  char *g = __nyancc_alloca(1);
  go_chan_recv(gate, g);
  if (go_mutex_lock(mu)) { counter++; go_mutex_unlock(mu); }
  go_wg_done(wg);
}
[[nyancc::go_abi]] int spawn_bumps(go_wg wg, go_chan gate, go_mutex mu, int n) {
  for (int i = 0; i < n; i++) GO(bump, wg, gate, mu);
  return n;
}
[[nyancc::go_abi]] unsigned long c_made_group(go_chan gate, go_mutex mu, int n) {
  go_wg wg = go_wg_make();
  go_wg_add(wg, n);
  for (int i = 0; i < n; i++) GO(bump, wg, gate, mu);
  return wg;
}
[[nyancc::go_abi]] long get_counter(void) { return counter; }
[[nyancc::go_abi]] void reset_counter(void) { counter = 0; }
[[nyancc::go_abi]] int c_trylock(go_mutex m) { return go_mutex_trylock(m) ? 1 : 0; }
[[nyancc::go_abi]] void c_unlock(go_mutex m) { go_mutex_unlock(m); }
[[nyancc::go_abi]] int c_wg_wait(go_wg wg) { return go_wg_wait(wg) ? 1 : 0; }
[[nyancc::go_abi]] void c_wg_done(go_wg wg) { go_wg_done(wg); }
[[nyancc::go_abi]] long c_len(go_chan c) { return (long)go_chan_len(c) * 1000 + (long)go_chan_cap(c); }
[[nyancc::go_abi]] void c_free(go_chan c) { go_chan_free(c); }
[[nyancc::go_abi]] unsigned long c_make(int size, int cap) { return go_chan_make(size, cap); }
[[nyancc::go_abi]] void c_close(go_chan c) { go_chan_close(c); }

[[nyancc::go_abi]] void worker(go_chan jobs, go_chan results, go_wg wg) {
  long long *j = __nyancc_alloca(8);
  while (go_chan_recv(jobs, j)) {
    *j = *j * *j;
    if (!go_chan_send(results, j)) break;
  }
  go_wg_done(wg);
}
[[nyancc::go_abi]] void closer(go_wg wg, go_chan results) {
  go_wg_wait(wg);
  go_chan_close(results);
}
[[nyancc::go_abi]] int start_pool(go_chan jobs, go_chan results, int n) {
  go_wg wg = go_wg_make();
  go_wg_add(wg, n);
  for (int i = 0; i < n; i++) GO(worker, jobs, results, wg);
  GO(closer, wg, results);
  return n;
}

[[nyancc::go_abi]] void blocked_recv(go_chan ch) { long long *p = __nyancc_alloca(8); go_chan_recv(ch, p); }
[[nyancc::go_abi]] void blocked_send(go_chan ch) { long long *p = __nyancc_alloca(8); *p = 1; go_chan_send(ch, p); }
[[nyancc::go_abi]] int spawn_blocked(go_chan r, go_chan s, int n) {
  for (int i = 0; i < n; i++) { GO(blocked_recv, r); GO(blocked_send, s); }
  return n;
}

[[nyancc::go_abi]] long deep(go_chan in, int n) {
  volatile char pad[200];
  pad[n % 200] = (char)n;
  if (n == 0) { long long *p = __nyancc_alloca(8); if (!go_chan_recv(in, p)) return -1; return (long)*p; }
  long r = deep(in, n - 1);
  return r + (char)(pad[n % 200] - (char)n) + 1;
}
[[nyancc::go_abi]] void deep_task(go_chan in, go_chan out, int n) {
  long long *p = __nyancc_alloca(8);
  *p = deep(in, n);
  go_chan_send(out, p);
}
[[nyancc::go_abi]] int start_deep(go_chan in, go_chan out, int n, int depth) {
  for (int i = 0; i < n; i++) GO(deep_task, in, out, depth);
  return n;
}
`

func goHostProgram(t testing.TB) *Program { return goRTProgram(t, goHostC) }

func call(t testing.TB, p *Program, name string, args ...uintptr) uintptr {
	t.Helper()
	var got uintptr
	var err error
	within(t, 60*time.Second, name, func() { got, err = p.Call(name, args...) })
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return got
}

func i32(v uintptr) int { return int(int32(v)) }

func fillPattern(b []byte, seed, i int) {
	for j := range b {
		b[j] = byte(seed + i*31 + j*7)
	}
}

func bytesOf[T any](v *T) []byte { return unsafe.Slice((*byte)(unsafe.Pointer(v)), unsafe.Sizeof(*v)) }

type pair64 struct{ A, B int64 }

// Elements of one size travel from the host to C (summed by C) and from C to
// the host (checked byte by byte), over buffered and unbuffered channels.
func hostTransfer[T any](t *testing.T, p *Program) {
	var zero T
	size := int(unsafe.Sizeof(zero))
	t.Run(fmt.Sprintf("%T", zero), func(t *testing.T) {
		const n = 200
		for _, capacity := range []int{0, 3} {
			ch, err := MakeChan[T](p, capacity)
			if err != nil {
				t.Fatal(err)
			}
			// Host to C.
			want := 0
			go func() {
				for i := 0; i < n; i++ {
					var v T
					fillPattern(bytesOf(&v), 5, i)
					if err := ch.Send(v); err != nil {
						t.Error(err)
						return
					}
				}
			}()
			for i := 0; i < n; i++ {
				var v T
				fillPattern(bytesOf(&v), 5, i)
				for _, b := range bytesOf(&v) {
					want += int(b)
				}
			}
			if got := int(call(t, p, "sum_recv", ch.Handle(), uintptr(size), n)); got != want {
				t.Errorf("capacity %d: C summed %d, want %d", capacity, got, want)
			}
			// C to host.
			var ret uintptr
			var cerr error
			done := make(chan struct{})
			go func() {
				defer close(done)
				ret, cerr = p.Call("send_pattern", ch.Handle(), uintptr(size), n, 9)
			}()
			for i := 0; i < n; i++ {
				v, ok := recvWithin(t, ch)
				if !ok {
					t.Fatalf("receive %d failed", i)
				}
				var w T
				fillPattern(bytesOf(&w), 9, i)
				if fmt.Sprint(bytesOf(&v)) != fmt.Sprint(bytesOf(&w)) {
					t.Fatalf("capacity %d element %d: %v, want %v", capacity, i, bytesOf(&v), bytesOf(&w))
				}
			}
			select {
			case <-done:
			case <-time.After(20 * time.Second):
				t.Fatal("send_pattern did not finish")
			}
			if cerr != nil || i32(ret) != n {
				t.Errorf("send_pattern: %d, %v", i32(ret), cerr)
			}
			if err := ch.Free(); err != nil {
				t.Error(err)
			}
		}
	})
}

func recvWithin[T any](t testing.TB, ch *Chan[T]) (v T, ok bool) {
	t.Helper()
	within(t, 30*time.Second, "receive", func() { v, ok = ch.Recv() })
	return
}

func TestHostTransferSizes(t *testing.T) {
	p := goHostProgram(t)
	for _, procs := range []int{1, 4} {
		old := runtime.GOMAXPROCS(procs)
		hostTransfer[uint8](t, p)
		hostTransfer[uint16](t, p)
		hostTransfer[uint32](t, p)
		hostTransfer[uint64](t, p)
		hostTransfer[[12]byte](t, p)
		hostTransfer[pair64](t, p)
		hostTransfer[[24]byte](t, p)
		hostTransfer[[33]byte](t, p)
		hostTransfer[[200]byte](t, p)
		runtime.GOMAXPROCS(old)
	}
}

// A channel that C made with go_chan_make is read by the host with the type
// of the same size; a record with a float and a 64-bit integer goes through a
// C goroutine and back.
func TestHostRecordsThroughC(t *testing.T) {
	type rec struct {
		A int32
		B float32
		C int64
	}
	p := goHostProgram(t)
	in, err := MakeChan[rec](p, 0)
	if err != nil {
		t.Fatal(err)
	}
	h := call(t, p, "c_make", unsafe.Sizeof(rec{}), 4)
	out, err := ChanOf[rec](p, h)
	if err != nil {
		t.Fatal(err)
	}
	const n = 300
	done := make(chan uintptr, 1)
	go func() {
		r, err := p.Call("rec_double", in.Handle(), out.Handle(), n)
		if err != nil {
			t.Error(err)
		}
		done <- r
	}()
	go func() {
		for i := 0; i < n; i++ {
			in.Send(rec{int32(i), float32(i) + 0.5, int64(i) << 33})
		}
	}()
	for i := 0; i < n; i++ {
		got, ok := recvWithin(t, out)
		want := rec{int32(2 * i), float32(2*i) + 1, int64(i) << 34}
		if !ok || got != want {
			t.Fatalf("%d: %v %v, want %v", i, got, ok, want)
		}
	}
	if r := <-done; i32(r) != n {
		t.Errorf("rec_double = %d", i32(r))
	}
}

// Close propagates both ways: the host closes and C's receive ends; C closes
// and the host ranges to the end.
func TestHostClosePropagation(t *testing.T) {
	p := goHostProgram(t)
	ch, _ := MakeChan[int32](p, 4)
	for i := 0; i < 3; i++ {
		ch.Send(int32(i))
	}
	done := make(chan int, 1)
	go func() {
		r, err := p.Call("count_until_closed", ch.Handle(), 4)
		if err != nil {
			t.Error(err)
		}
		done <- i32(r)
	}()
	time.Sleep(20 * time.Millisecond)
	if err := ch.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case n := <-done:
		if n != 3 {
			t.Errorf("C counted %d elements", n)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("C receive did not end after the host's close")
	}
	if err := ch.Close(); !errors.Is(err, ErrChanClosed) {
		t.Errorf("second close: %v", err)
	}

	// C closes (unbuffered: the range on this side drives it).
	ch2, _ := MakeChan[int32](p, 0)
	var sum, count int32
	go p.Call("fill_close", ch2.Handle(), 10)
	within(t, 20*time.Second, "range", func() {
		for v := range ch2.Chan() {
			sum += v
			count++
		}
	})
	if count != 10 || sum != 3*45 {
		t.Errorf("ranged %d elements, sum %d", count, sum)
	}
	if _, ready, ok := ch2.TryRecv(); !ready || ok {
		t.Errorf("after close: ready %v ok %v", ready, ok)
	}
	// C closes a channel that C made: the typed view sees it.
	h := call(t, p, "c_make", 4, 1)
	c3, _ := ChanOf[int32](p, h)
	call(t, p, "c_close", h)
	if _, ok := c3.Recv(); ok {
		t.Error("Recv on a channel closed by C")
	}
	if err := c3.Send(1); !errors.Is(err, ErrChanClosed) {
		t.Errorf("Send on a channel closed by C: %v", err)
	}
}

// go_select in C over two channels made by the host, and a Go select over
// two channels that C made (and that C goroutines feed).
func TestHostSelectAcrossLanguages(t *testing.T) {
	p := goHostProgram(t)
	a, _ := MakeChan[int32](p, 0)
	b, _ := MakeChan[int64](p, 3)
	go func() {
		for i := 1; i <= 100; i++ {
			a.Send(int32(i))
			if i <= 50 {
				b.Send(int64(i))
			}
		}
		a.Close()
		b.Close()
	}()
	if got := call(t, p, "select2", a.Handle(), b.Handle()); i32(got) != 5050*10000+1275 {
		t.Errorf("select2 = %d", i32(got))
	}

	const n = 50
	ha := call(t, p, "make_two", n)
	hb := call(t, p, "second")
	ca, err := ChanOf[int32](p, ha)
	if err != nil {
		t.Fatal(err)
	}
	cb, err := ChanOf[int32](p, hb)
	if err != nil {
		t.Fatal(err)
	}
	sa, sb := 0, 0
	xa, xb := ca.Chan(), cb.Chan()
	timeout := time.After(30 * time.Second)
	for xa != nil || xb != nil {
		select {
		case v, ok := <-xa:
			if !ok {
				xa = nil
				break
			}
			sa += int(v)
		case v, ok := <-xb:
			if !ok {
				xb = nil
				break
			}
			sb += int(v)
		case <-timeout:
			t.Fatal("select timeout")
		}
	}
	if sa != n*(n-1)/2 || sb != n*1000+n*(n-1)/2 {
		t.Errorf("sums %d %d", sa, sb)
	}
}

// Wait groups and mutexes in both directions.
func TestHostSyncWithC(t *testing.T) {
	p := goHostProgram(t)
	const n = 20
	// Made by the host, finished by C goroutines gated by a host channel.
	call(t, p, "reset_counter")
	wg, _ := p.NewWaitGroup()
	mu, _ := p.NewMutex()
	gate, _ := MakeChan[byte](p, 0)
	if err := wg.Add(n); err != nil {
		t.Fatal(err)
	}
	call(t, p, "spawn_bumps", wg.Handle(), gate.Handle(), mu.Handle(), n)
	waited := make(chan error, 1)
	go func() { waited <- wg.Wait() }()
	select {
	case <-waited:
		t.Fatal("Wait returned while C goroutines are gated")
	case <-time.After(30 * time.Millisecond):
	}
	// The host holds the mutex: the released C goroutines queue on it.
	if err := mu.Lock(); err != nil {
		t.Fatal(err)
	}
	gate.Close()
	time.Sleep(30 * time.Millisecond)
	if got := call(t, p, "get_counter"); got != 0 {
		t.Errorf("counter %d while the host holds the mutex", got)
	}
	if got := call(t, p, "c_trylock", mu.Handle()); got != 0 {
		t.Errorf("C trylock on a mutex the host holds: %d", got)
	}
	if err := mu.Unlock(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-waited:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Wait did not return")
	}
	if got := call(t, p, "get_counter"); got != n {
		t.Errorf("counter %d, want %d", got, n)
	}
	// C locks, the host sees it held and unlocks it.
	if got := call(t, p, "c_trylock", mu.Handle()); got != 1 {
		t.Error("C trylock on a free mutex")
	}
	if ok, err := mu.TryLock(); ok || err != nil {
		t.Errorf("host TryLock on a mutex C holds: %v %v", ok, err)
	}
	if err := mu.Unlock(); err != nil {
		t.Errorf("host unlock of C's lock: %v", err)
	}
	if err := mu.Unlock(); err == nil {
		t.Error("unlock of an unlocked mutex")
	}

	// Made by C, waited for by the host.
	call(t, p, "reset_counter")
	gate2, _ := MakeChan[byte](p, 0)
	h := call(t, p, "c_made_group", gate2.Handle(), mu.Handle(), n)
	cwg, err := p.WaitGroup(h)
	if err != nil {
		t.Fatal(err)
	}
	gate2.Close()
	within(t, 30*time.Second, "wait", func() {
		if err := cwg.Wait(); err != nil {
			t.Error(err)
		}
	})
	if got := call(t, p, "get_counter"); got != n {
		t.Errorf("counter %d, want %d", got, n)
	}
	// The host finishes what C waits for.
	hw, _ := p.NewWaitGroup()
	hw.Add(1)
	res := make(chan uintptr, 1)
	go func() { r, _ := p.Call("c_wg_wait", hw.Handle()); res <- r }()
	time.Sleep(20 * time.Millisecond)
	select {
	case <-res:
		t.Fatal("C wait returned early")
	default:
	}
	hw.Done()
	select {
	case r := <-res:
		if r != 1 {
			t.Errorf("c_wg_wait = %d", r)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("c_wg_wait did not return")
	}
	// The host's counter error is an error.
	if err := hw.Done(); err == nil || !strings.Contains(err.Error(), "negative") {
		t.Errorf("Done at zero: %v", err)
	}
}

// A pool of C goroutines fed by a host channel, results on another.
func TestHostPool(t *testing.T) {
	p := goHostProgram(t)
	for _, procs := range []int{1, 4} {
		old := runtime.GOMAXPROCS(procs)
		jobs, _ := MakeChan[int64](p, 0)
		results, _ := MakeChan[int64](p, 8)
		call(t, p, "start_pool", jobs.Handle(), results.Handle(), 5)
		const n = 2000
		go func() {
			for i := 1; i <= n; i++ {
				jobs.Send(int64(i))
			}
			jobs.Close()
		}()
		var sum int64
		count := 0
		within(t, 60*time.Second, "pool", func() {
			for {
				v, ok := results.Recv()
				if !ok {
					return
				}
				sum += v
				count++
			}
		})
		if count != n || sum != int64(n)*(n+1)*(2*n+1)/6 {
			t.Errorf("procs %d: %d results, sum %d", procs, count, sum)
		}
		jobs.Free()
		results.Free()
		runtime.GOMAXPROCS(old)
	}
}

// Errors for handles that the host passes to C or takes from C.
func TestHostHandlesWithC(t *testing.T) {
	p := goHostProgram(t)
	c, _ := MakeChan[int32](p, 5)
	c.Send(1)
	if got := call(t, p, "c_len", c.Handle()); got != 1005 {
		t.Errorf("c_len = %d", got)
	}
	call(t, p, "c_free", c.Handle())
	if _, err := ChanOf[int32](p, c.Handle()); !errors.Is(err, ErrInvalidHandle) {
		t.Errorf("handle freed by C: %v", err)
	}
	if err := c.Free(); !errors.Is(err, ErrInvalidHandle) {
		t.Errorf("Free after C freed: %v", err)
	}
	if msg := panics(func() { p.Call("c_len", c.Handle()) }); !strings.Contains(msg, "invalid channel handle") {
		t.Errorf("C with a stale handle: %q", msg)
	}
	// A host channel freed by the host is invalid for C.
	d, _ := MakeChan[int64](p, 1)
	d.Free()
	if msg := panics(func() { p.Call("c_len", d.Handle()) }); !strings.Contains(msg, "invalid channel handle") {
		t.Errorf("C with a handle freed by the host: %q", msg)
	}
	// A wait group handle is not a channel for C, and not one for the host.
	wg, _ := p.NewWaitGroup()
	if msg := panics(func() { p.Call("c_len", wg.Handle()) }); !strings.Contains(msg, "not a channel") {
		t.Errorf("wait group as channel: %q", msg)
	}
	if _, err := ChanOf[int32](p, wg.Handle()); !errors.Is(err, ErrInvalidHandle) {
		t.Errorf("wait group as channel for the host: %v", err)
	}
	// An element size of C's that the host's T does not have.
	h := call(t, p, "c_make", 12, 1)
	if _, err := ChanOf[int64](p, h); !errors.Is(err, ErrInvalidHandle) {
		t.Errorf("12-byte channel as int64: %v", err)
	}
	if _, err := ChanOf[[12]byte](p, h); err != nil {
		t.Error(err)
	}
	// Another program's handle.
	q := goHostProgram(t)
	if _, err := ChanOf[[12]byte](q, h); !errors.Is(err, ErrInvalidHandle) {
		t.Errorf("handle of another program: %v", err)
	}
}

// Close releases C goroutines blocked on host channels and host goroutines
// blocked on the same: nothing is left, and Close returns.
func TestHostCloseWithBlocked(t *testing.T) {
	runtime.GC()
	before := runtime.NumGoroutine()
	p := goHostProgram(t)
	r, _ := MakeChan[int64](p, 0)
	s, _ := MakeChan[int64](p, 0)
	const n = 20
	call(t, p, "spawn_blocked", r.Handle(), s.Handle(), n)
	var wg sync.WaitGroup
	var released int32
	var mu sync.Mutex
	for i := 0; i < n; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if _, ok := r.Recv(); !ok {
				mu.Lock()
				released++
				mu.Unlock()
			}
		}()
		go func() {
			defer wg.Done()
			if err := s.Send(1); errors.Is(err, execution.ErrClosed) {
				mu.Lock()
				released++
				mu.Unlock()
			}
		}()
	}
	time.Sleep(100 * time.Millisecond)
	closed := make(chan error, 1)
	go func() { closed <- p.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Close did not return with goroutines blocked on host channels")
	}
	within(t, 10*time.Second, "host goroutines", wg.Wait)
	if released < 2*n-2 {
		// The C goroutines may rendezvous with the host ones before Close.
		t.Errorf("%d of %d host goroutines were released by Close", released, 2*n)
	}
	// The handles are gone, the program refuses new ones.
	if _, err := ChanOf[int64](p, r.Handle()); err == nil {
		t.Error("ChanOf after Close")
	}
	if _, err := p.NewChan(4, 1); !errors.Is(err, execution.ErrClosed) {
		t.Errorf("NewChan after Close: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if now := runtime.NumGoroutine(); now > before {
		t.Errorf("goroutines: %d before, %d after Close", before, now)
	}
}

// Goroutines parked on host channels deep in recursion survive garbage
// collections and stack growth while the host exchanges values.
func TestHostGCStackGrowthWithC(t *testing.T) {
	p := goHostProgram(t)
	in, _ := MakeChan[int64](p, 0)
	out, _ := MakeChan[int64](p, 16)
	const tasks, depth = 8, 400
	call(t, p, "start_deep", in.Handle(), out.Handle(), tasks, depth)
	stop := make(chan struct{})
	gcDone := make(chan struct{})
	go func() {
		defer close(gcDone)
		for {
			select {
			case <-stop:
				return
			default:
				runtime.GC()
				time.Sleep(2 * time.Millisecond)
			}
		}
	}()
	time.Sleep(50 * time.Millisecond)
	for i := 0; i < tasks; i++ {
		if err := in.Send(int64(1000 * (i + 1))); err != nil {
			t.Fatal(err)
		}
	}
	sum := int64(0)
	for i := 0; i < tasks; i++ {
		v, ok := recvWithin(t, out)
		if !ok {
			t.Fatal("closed")
		}
		sum += v
	}
	close(stop)
	<-gcDone
	want := int64(0)
	for i := 0; i < tasks; i++ {
		want += int64(1000*(i+1)) + depth
	}
	if sum != want {
		t.Errorf("sum %d, want %d", sum, want)
	}
}

// Many host goroutines and C goroutines on the same channels with one and
// four procs, and no goroutine left afterwards.
func TestHostStressWithC(t *testing.T) {
	runtime.GC()
	before := runtime.NumGoroutine()
	for _, procs := range []int{1, 4} {
		old := runtime.GOMAXPROCS(procs)
		p := goHostProgram(t)
		jobs, _ := MakeChan[int64](p, 4)
		results, _ := MakeChan[int64](p, 4)
		call(t, p, "start_pool", jobs.Handle(), results.Handle(), 8)
		const producers, per = 6, 1500
		var pw sync.WaitGroup
		for k := 0; k < producers; k++ {
			pw.Add(1)
			go func(k int) {
				defer pw.Done()
				for i := 1; i <= per; i++ {
					if err := jobs.Send(int64(k*per + i)); err != nil {
						t.Error(err)
						return
					}
				}
			}(k)
		}
		go func() { pw.Wait(); jobs.Close() }()
		var sum int64
		count := 0
		within(t, 60*time.Second, "stress", func() {
			for {
				v, ok := results.Recv()
				if !ok {
					return
				}
				sum += v
				count++
			}
		})
		var want int64
		for i := int64(1); i <= producers*per; i++ {
			want += i * i
		}
		if count != producers*per || sum != want {
			t.Errorf("procs %d: %d results, sum %d want %d", procs, count, sum, want)
		}
		if err := p.Close(); err != nil {
			t.Error(err)
		}
		runtime.GOMAXPROCS(old)
	}
	deadline := time.Now().Add(10 * time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if now := runtime.NumGoroutine(); now > before {
		t.Errorf("goroutines: %d before, %d after", before, now)
	}
}

// RegisterChan: a channel that the host made and ranges over, fed by C.
func TestHostRegisterWithC(t *testing.T) {
	p := goHostProgram(t)
	own := make(chan float32, 2)
	c, err := RegisterChan(p, own)
	if err != nil {
		t.Fatal(err)
	}
	own <- 1.5
	if got := call(t, p, "sum_recv", c.Handle(), 4, 1); got == uintptr(1<<32-1) || got == 0 {
		t.Errorf("sum_recv of 1.5f = %d", got)
	}
	go p.Call("fill_close", c.Handle(), 5)
	var got []float32
	within(t, 20*time.Second, "range", func() {
		for v := range own {
			got = append(got, v)
		}
	})
	// fill_close sends ints: the same 4 bytes, read as float32 by the host.
	if len(got) != 5 {
		t.Errorf("host ranged %d elements", len(got))
	}
	// Handing a float channel to C that expects ints is C's business; the
	// bytes are equal.
	if fmt.Sprint(got[0]) != "0" {
		t.Errorf("first element %v", got[0])
	}
}

// A program has a runtime when it includes the header, even if its C code
// only uses handles that the host made; a program without the header has
// none and says so.
func TestHostRuntimeFollowsHeader(t *testing.T) {
	p := goRTProgram(t, `[[nyancc::go_abi]] int send1(go_chan c) { int *v = __nyancc_alloca(4); *v = 7; return go_chan_try_send(c, v); }`)
	c, err := MakeChan[int32](p, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := call(t, p, "send1", c.Handle()); got != 1 {
		t.Fatalf("send1 = %d", got)
	}
	if v, ok := c.Recv(); !ok || v != 7 {
		t.Errorf("received %v %v", v, ok)
	}
	plain, err := CompileProgram(goABIUnits(`int f(void) { return 1; }`), defaultSpec(), abiC())
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	if _, err := plain.NewChan(4, 1); err == nil || !strings.Contains(err.Error(), "<nyancc/go.h>") {
		t.Errorf("program without the header: %v", err)
	}
}
