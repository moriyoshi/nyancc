//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"runtime"
	"sync"
	"testing"
)

// Latency of the operations of <nyancc/go.h> against plain Go channels
// (docs/GOROUTINES.md, "Cost"). Run with -bench GoChan -benchtime 1000000x
// -cpu 1,2,8 on a quiet core.

const goRTBenchSource = `
[[nyancc::go_abi]] void produce(go_chan out, int n) {
  int *p = __nyancc_alloca(4);
  for (int i = 0; i < n; i++) { *p = i; go_chan_send(out, p); }
  go_chan_close(out);
}
[[nyancc::go_abi]] int transfer(int n, int cap) {
  go_chan c = go_chan_make(4, cap);
  GO(produce, c, n);
  int *p = __nyancc_alloca(4);
  int s = 0;
  while (go_chan_recv(c, p)) s += *p;
  go_chan_free(c);
  return s;
}
[[nyancc::go_abi]] int tries(int n) {
  go_chan c = go_chan_make(4, 1);
  int *p = __nyancc_alloca(4);
  int s = 0;
  for (int i = 0; i < n; i++) { *p = i; s += go_chan_try_send(c, p); s += go_chan_try_recv(c, p); }
  go_chan_free(c);
  return s;
}
[[nyancc::go_abi]] int lens(int n) {
  go_chan c = go_chan_make(4, 1);
  int s = 0;
  for (int i = 0; i < n; i++) s += (int)go_chan_len(c);
  go_chan_free(c);
  return s;
}
[[nyancc::go_abi]] int makes(int n) {
  for (int i = 0; i < n; i++) { go_chan c = go_chan_make(4, 1); go_chan_free(c); }
  return 0;
}
static go_chan done;
[[nyancc::go_abi]] void child(int v) { go_chan_close(done); }
static go_chan reuse;
[[nyancc::go_abi]] void child2(int v) { static char one = 1; go_chan_try_send(reuse, &one); }
[[nyancc::go_abi]] int spawnsReuse(int n) {
  char *p = __nyancc_alloca(1);
  reuse = go_chan_make(1, 1);
  for (int i = 0; i < n; i++) { GO(child2, i); go_chan_recv(reuse, p); }
  go_chan_free(reuse);
  return 0;
}
[[nyancc::go_abi]] int spawns(int n) {
  char *p = __nyancc_alloca(1);
  for (int i = 0; i < n; i++) { done = go_chan_make(1, 0); GO(child, i); go_chan_recv(done, p); go_chan_free(done); }
  return 0;
}
`

const goRTSyncBenchSource = `
[[nyancc::go_abi]] int select2(int n) {
  go_chan a = go_chan_make(4, 1), b = go_chan_make(4, 1);
  int *v = __nyancc_alloca(8);
  go_case *cs = __nyancc_alloca(2 * sizeof *cs);
  cs[0] = GO_RECV_CASE(a, &v[0]); cs[1] = GO_RECV_CASE(b, &v[1]);
  go_chan_try_send(a, v); go_chan_try_send(b, v);
  int s = 0;
  for (int i = 0; i < n; i++) {
    int k = go_select(cs, 2, false);
    s += k;
    go_chan_try_send(k ? b : a, v);
  }
  go_chan_free(a); go_chan_free(b);
  return s;
}
[[nyancc::go_abi]] int select2default(int n) {
  go_chan a = go_chan_make(4, 1), b = go_chan_make(4, 1);
  int *v = __nyancc_alloca(8);
  go_case *cs = __nyancc_alloca(2 * sizeof *cs);
  cs[0] = GO_RECV_CASE(a, &v[0]); cs[1] = GO_RECV_CASE(b, &v[1]);
  int s = 0;
  for (int i = 0; i < n; i++) s += go_select(cs, 2, true);
  go_chan_free(a); go_chan_free(b);
  return s;
}
[[nyancc::go_abi]] int wgs(int n) {
  go_wg w = go_wg_make();
  for (int i = 0; i < n; i++) { go_wg_add(w, 1); go_wg_done(w); }
  go_wg_free(w);
  return 0;
}
[[nyancc::go_abi]] int mutexes(int n) {
  go_mutex m = go_mutex_make();
  for (int i = 0; i < n; i++) { go_mutex_lock(m); go_mutex_unlock(m); }
  go_mutex_free(m);
  return 0;
}
[[nyancc::go_abi]] int onces(int n) {
  go_once o = go_once_make();
  int s = 0;
  if (go_once_begin(o) == 1) go_once_end(o);
  for (int i = 0; i < n; i++) s += go_once_begin(o);
  go_once_free(o);
  return s;
}
static go_wg group;
[[nyancc::go_abi]] void leaf(int i) { go_wg_done(group); }
[[nyancc::go_abi]] int fanout(int n) {
  group = go_wg_make();
  for (int i = 0; i < n; i++) { go_wg_add(group, 1); GO(leaf, i); }
  go_wg_wait(group);
  go_wg_free(group);
  return 0;
}
[[nyancc::go_abi]] int afters(int n) {
  for (int i = 0; i < n; i++) { go_chan t = go_after(3600ll * 1000000000); go_chan_free(t); }
  return 0;
}
`

func goRTSyncBench(b *testing.B, entry string) {
	program := goRTProgram(b, goRTSyncBenchSource)
	b.ResetTimer()
	if _, err := program.Call(entry, uintptr(b.N)); err != nil {
		b.Fatal(err)
	}
}

func BenchmarkGoSelect2ReadyC(b *testing.B)     { goRTSyncBench(b, "select2") }
func BenchmarkGoSelect2DefaultC(b *testing.B)   { goRTSyncBench(b, "select2default") }
func BenchmarkGoWaitGroupAddDoneC(b *testing.B) { goRTSyncBench(b, "wgs") }
func BenchmarkGoMutexUncontendedC(b *testing.B) { goRTSyncBench(b, "mutexes") }
func BenchmarkGoOnceDoneC(b *testing.B)         { goRTSyncBench(b, "onces") }
func BenchmarkGoFanOutWaitGroupC(b *testing.B)  { goRTSyncBench(b, "fanout") }
func BenchmarkGoAfterFreeC(b *testing.B)        { goRTSyncBench(b, "afters") }

func BenchmarkGoSelect2ReadyGo(b *testing.B) {
	x, y := make(chan int32, 1), make(chan int32, 1)
	x <- 0
	y <- 0
	s := 0
	for i := 0; i < b.N; i++ {
		select {
		case <-x:
			x <- 0
		case <-y:
			y <- 0
			s++
		}
	}
	runtime.KeepAlive(s)
}

func BenchmarkGoSelect2DefaultGo(b *testing.B) {
	x, y := make(chan int32, 1), make(chan int32, 1)
	s := 0
	for i := 0; i < b.N; i++ {
		select {
		case <-x:
		case <-y:
			s++
		default:
			s--
		}
	}
	runtime.KeepAlive(s)
}

func BenchmarkGoWaitGroupAddDoneGo(b *testing.B) {
	var wg sync.WaitGroup
	for i := 0; i < b.N; i++ {
		wg.Add(1)
		wg.Done()
	}
}

func BenchmarkGoMutexUncontendedGo(b *testing.B) {
	var m sync.Mutex
	for i := 0; i < b.N; i++ {
		m.Lock()
		m.Unlock()
	}
}

func BenchmarkGoOnceDoneGo(b *testing.B) {
	var o sync.Once
	n := 0
	o.Do(func() { n++ })
	for i := 0; i < b.N; i++ {
		o.Do(func() { n++ })
	}
}

func BenchmarkGoFanOutWaitGroupGo(b *testing.B) {
	var wg sync.WaitGroup
	for i := 0; i < b.N; i++ {
		wg.Add(1)
		go func() { wg.Done() }()
	}
	wg.Wait()
}

// Elements of 16 bytes have no typed channel of their own: they take the
// reflect path (docs/GOROUTINES.md, "Cost").
const goRTWideBenchSource = `
typedef struct { ll a, b; } pair;
[[nyancc::go_abi]] void producew(go_chan out, int n) {
  pair *p = __nyancc_alloca(sizeof *p);
  for (int i = 0; i < n; i++) { p->a = i; p->b = 0; go_chan_send(out, p); }
  go_chan_close(out);
}
[[nyancc::go_abi]] int transferw(int n, int cap) {
  go_chan c = go_chan_make(sizeof(pair), cap);
  GO(producew, c, n);
  pair *p = __nyancc_alloca(sizeof *p);
  ll s = 0;
  while (go_chan_recv(c, p)) s += p->a;
  go_chan_free(c);
  return (int)s;
}
[[nyancc::go_abi]] int triesw(int n) {
  go_chan c = go_chan_make(sizeof(pair), 1);
  pair *p = __nyancc_alloca(sizeof *p);
  int s = 0;
  for (int i = 0; i < n; i++) { p->a = i; s += go_chan_try_send(c, p); s += go_chan_try_recv(c, p); }
  go_chan_free(c);
  return s;
}
`

// Contended mutex and wait group, and a select with a send case.
const goRTContendedBenchSource = `
static go_mutex mx;
static go_wg done;
static int counter;
[[nyancc::go_abi]] void worker(int n) {
  for (int i = 0; i < n; i++) { go_mutex_lock(mx); counter++; go_mutex_unlock(mx); }
  go_wg_done(done);
}
[[nyancc::go_abi]] int contended(int n, int k) {
  mx = go_mutex_make(); done = go_wg_make(); counter = 0;
  for (int i = 0; i < k; i++) { go_wg_add(done, 1); GO(worker, n / k); }
  go_wg_wait(done);
  go_wg_free(done); go_mutex_free(mx);
  return counter;
}
[[nyancc::go_abi]] int selsend(int n) {
  go_chan a = go_chan_make(4, 1), b = go_chan_make(4, 1);
  int *v = __nyancc_alloca(8);
  go_case *cs = __nyancc_alloca(2 * sizeof *cs);
  cs[0] = GO_SEND_CASE(a, &v[0]); cs[1] = GO_RECV_CASE(b, &v[1]);
  int s = 0;
  for (int i = 0; i < n; i++) {
    s += go_select(cs, 2, false);
    go_chan_try_recv(a, v);
  }
  go_chan_free(a); go_chan_free(b);
  return s;
}
// A select that blocks: a producer goroutine feeds one of two channels.
static go_chan fa, fb;
[[nyancc::go_abi]] void feeder(int n) {
  int *p = __nyancc_alloca(4);
  for (int i = 0; i < n; i++) { *p = i; go_chan_send(i & 1 ? fb : fa, p); }
  go_chan_close(fa); go_chan_close(fb);
}
[[nyancc::go_abi]] int selblock(int n) {
  fa = go_chan_make(4, 0); fb = go_chan_make(4, 0);
  go_chan a = fa, b = fb;
  int *v = __nyancc_alloca(8);
  go_case *cs = __nyancc_alloca(2 * sizeof *cs);
  GO(feeder, n);
  int s = 0;
  for (;;) {
    cs[0] = GO_RECV_CASE(a, &v[0]); cs[1] = GO_RECV_CASE(b, &v[1]);
    int k = go_select(cs, 2, false);
    if (k < 0) break;
    if (!cs[k].ok) { if (k == 0) a = 0; else b = 0; if (!a && !b) break; continue; }
    s++;
  }
  go_chan_free(fa); go_chan_free(fb);
  return s;
}
`

func goRTWideBench(b *testing.B, entry string, args ...uintptr) {
	program := goRTProgram(b, goRTWideBenchSource)
	b.ResetTimer()
	if _, err := program.Call(entry, append([]uintptr{uintptr(b.N)}, args...)...); err != nil {
		b.Fatal(err)
	}
}

func BenchmarkGoChanUnbuffered16C(b *testing.B)  { goRTWideBench(b, "transferw", 0) }
func BenchmarkGoChanBuffered64x16C(b *testing.B) { goRTWideBench(b, "transferw", 64) }
func BenchmarkGoChanTryPair16C(b *testing.B)     { goRTWideBench(b, "triesw") }

func BenchmarkGoChanUnbuffered16Go(b *testing.B) {
	type pair struct{ a, b int64 }
	c := make(chan pair)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < b.N; i++ {
			c <- pair{int64(i), 0}
		}
		close(c)
	}()
	var s int64
	for v := range c {
		s += v.a
	}
	wg.Wait()
	runtime.KeepAlive(s)
}

func BenchmarkGoChanBuffered64x16Go(b *testing.B) {
	type pair struct{ a, b int64 }
	c := make(chan pair, 64)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < b.N; i++ {
			c <- pair{int64(i), 0}
		}
		close(c)
	}()
	var s int64
	for v := range c {
		s += v.a
	}
	wg.Wait()
	runtime.KeepAlive(s)
}

func BenchmarkGoChanTryPair16Go(b *testing.B) {
	type pair struct{ a, b int64 }
	c := make(chan pair, 1)
	s := 0
	for i := 0; i < b.N; i++ {
		select {
		case c <- pair{int64(i), 0}:
			s++
		default:
		}
		select {
		case <-c:
			s++
		default:
		}
	}
	runtime.KeepAlive(s)
}

func BenchmarkGoMutexContendedC(b *testing.B) {
	program := goRTProgram(b, goRTContendedBenchSource)
	b.ResetTimer()
	if _, err := program.Call("contended", uintptr(b.N), 4); err != nil {
		b.Fatal(err)
	}
}

func BenchmarkGoMutexContendedGo(b *testing.B) {
	var m sync.Mutex
	var wg sync.WaitGroup
	n := 0
	for k := 0; k < 4; k++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < b.N/4; i++ {
				m.Lock()
				n++
				m.Unlock()
			}
		}()
	}
	wg.Wait()
}

func BenchmarkGoSelect2SendC(b *testing.B) {
	program := goRTProgram(b, goRTContendedBenchSource)
	b.ResetTimer()
	if _, err := program.Call("selsend", uintptr(b.N)); err != nil {
		b.Fatal(err)
	}
}

func BenchmarkGoSelect2SendGo(b *testing.B) {
	x, y := make(chan int32, 1), make(chan int32, 1)
	s := 0
	for i := 0; i < b.N; i++ {
		select {
		case x <- 0:
			s++
		case <-y:
		}
		<-x
	}
	runtime.KeepAlive(s)
}

func BenchmarkGoSelectBlockC(b *testing.B) {
	program := goRTProgram(b, goRTContendedBenchSource)
	b.ResetTimer()
	if _, err := program.Call("selblock", uintptr(b.N)); err != nil {
		b.Fatal(err)
	}
}

func BenchmarkGoSelectBlockGo(b *testing.B) {
	x, y := make(chan int32), make(chan int32)
	go func() {
		for i := 0; i < b.N; i++ {
			if i&1 == 1 {
				y <- int32(i)
			} else {
				x <- int32(i)
			}
		}
		close(x)
		close(y)
	}()
	s := 0
	for x != nil || y != nil {
		select {
		case _, ok := <-x:
			if !ok {
				x = nil
			} else {
				s++
			}
		case _, ok := <-y:
			if !ok {
				y = nil
			} else {
				s++
			}
		}
	}
	runtime.KeepAlive(s)
}

func BenchmarkGoChanTryPairGo(b *testing.B) {
	c := make(chan int32, 1)
	s := 0
	for i := 0; i < b.N; i++ {
		select {
		case c <- int32(i):
			s++
		default:
		}
		select {
		case <-c:
			s++
		default:
		}
	}
	runtime.KeepAlive(s)
}

func BenchmarkGoChanLenGo(b *testing.B) {
	c := make(chan int32, 1)
	s := 0
	for i := 0; i < b.N; i++ {
		s += len(c)
	}
	runtime.KeepAlive(s)
}

func BenchmarkGoChanMakeFreeC(b *testing.B) { goRTBench(b, "makes") }

func BenchmarkGoChanMakeFreeGo(b *testing.B) {
	for i := 0; i < b.N; i++ {
		c := make(chan int32, 1)
		runtime.KeepAlive(c)
	}
}

func goRTBench(b *testing.B, entry string, args ...uintptr) {
	program := goRTProgram(b, goRTBenchSource)
	b.ResetTimer()
	if _, err := program.Call(entry, append([]uintptr{uintptr(b.N)}, args...)...); err != nil {
		b.Fatal(err)
	}
}

func BenchmarkGoChanUnbufferedC(b *testing.B) { goRTBench(b, "transfer", 0) }
func BenchmarkGoChanBuffered64C(b *testing.B) { goRTBench(b, "transfer", 64) }
func BenchmarkGoChanTryPairC(b *testing.B)    { goRTBench(b, "tries") }
func BenchmarkGoChanLenC(b *testing.B)        { goRTBench(b, "lens") }
func BenchmarkGoSpawnRoundTripC(b *testing.B) { goRTBench(b, "spawns") }

// A goroutine that signals a channel made once: the cost of GO itself, without
// the make and free of a channel in the loop.
func BenchmarkGoSpawnReuseC(b *testing.B) { goRTBench(b, "spawnsReuse") }
func BenchmarkGoSpawnReuseGo(b *testing.B) {
	c := make(chan byte, 1)
	for i := 0; i < b.N; i++ {
		go func() {
			select {
			case c <- 1:
			default:
			}
		}()
		<-c
	}
}

func goBenchTransfer(b *testing.B, capacity int) {
	c := make(chan int32, capacity)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < b.N; i++ {
			c <- int32(i)
		}
		close(c)
	}()
	var s int32
	for v := range c {
		s += v
	}
	wg.Wait()
	runtime.KeepAlive(s)
}

func BenchmarkGoChanUnbufferedGo(b *testing.B) { goBenchTransfer(b, 0) }
func BenchmarkGoChanBuffered64Go(b *testing.B) { goBenchTransfer(b, 64) }
func BenchmarkGoSpawnRoundTripGo(b *testing.B) {
	for i := 0; i < b.N; i++ {
		done := make(chan struct{})
		go func() { close(done) }()
		<-done
	}
}
