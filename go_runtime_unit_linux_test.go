//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"
)

// Tests of the Go side of <nyancc/go.h> that run no generated code: the call
// -outs are called as Go functions on a program runtime of their own, so that
// they also run under the race detector (-race; the generated code cannot).

func goUnitRuntime(t testing.TB) *goProgramRuntime {
	t.Helper()
	rt := newGoProgramRuntime()
	t.Cleanup(func() { rt.release() })
	return rt
}

// TestGoUnitMutexExclusion: many goroutines on one mutex see mutual
// exclusion and lose no increment, and a quit releases the waiters with false.
func TestGoUnitMutexExclusion(t *testing.T) {
	rt := goUnitRuntime(t)
	m := goRTMutexMake(rt.id)
	var inside atomic.Int32
	counter := 0
	var wg sync.WaitGroup
	const workers, rounds = 8, 2000
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < rounds; i++ {
				if !goRTMutexLock(m) {
					t.Error("lock failed")
					return
				}
				if inside.Add(1) != 1 {
					t.Error("two goroutines inside")
				}
				counter++
				inside.Add(-1)
				goRTMutexUnlock(m)
			}
		}()
	}
	wg.Wait()
	if counter != workers*rounds {
		t.Errorf("counter %d, want %d", counter, workers*rounds)
	}
	if goRTMutexTryLock(m) != true || goRTMutexTryLock(m) != false {
		t.Error("trylock on a free mutex, then on a held one")
	}
	goRTMutexUnlock(m)
	if msg := panics(func() { goRTMutexUnlock(m) }); !strings.Contains(msg, "unlock of unlocked mutex") {
		t.Errorf("double unlock: %q", msg)
	}
}

func TestGoUnitMutexQuitReleasesWaiters(t *testing.T) {
	rt := goUnitRuntime(t)
	m := goRTMutexMake(rt.id)
	if !goRTMutexLock(m) {
		t.Fatal("free mutex not taken")
	}
	const waiters = 20
	results := make(chan bool, waiters)
	for i := 0; i < waiters; i++ {
		go func() { results <- goRTMutexLock(m) }()
	}
	time.Sleep(30 * time.Millisecond)
	rt.shutdown()
	for i := 0; i < waiters; i++ {
		select {
		case ok := <-results:
			if ok {
				t.Error("a waiter got the lock while it was held")
			}
		case <-time.After(10 * time.Second):
			t.Fatal("a waiter was not released by the quit")
		}
	}
	// A free mutex is taken even while the program is closing.
	goRTMutexUnlock(m)
	if !goRTMutexLock(m) {
		t.Error("free mutex refused during shutdown")
	}
}

// A woken waiter that is beaten by a newcomer waits again; no wake is lost.
func TestGoUnitMutexHandOffChurn(t *testing.T) {
	rt := goUnitRuntime(t)
	m := goRTMutexMake(rt.id)
	var wg sync.WaitGroup
	var done atomic.Int64
	for w := 0; w < 16; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				goRTMutexLock(m)
				if i%50 == 0 {
					time.Sleep(50 * time.Microsecond) // hold it long enough to queue
				}
				done.Add(1)
				goRTMutexUnlock(m)
			}
		}()
	}
	finished := make(chan struct{})
	go func() { wg.Wait(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(60 * time.Second):
		t.Fatal("waiters stuck: a wake-up was lost")
	}
	if done.Load() != 16*500 {
		t.Errorf("%d critical sections", done.Load())
	}
}

func TestGoUnitWaitGroup(t *testing.T) {
	rt := goUnitRuntime(t)
	w := goRTWGMake(rt.id)
	if !goRTWGWait(w) {
		t.Error("wait on zero blocked")
	}
	for round := 0; round < 200; round++ {
		const n = 6
		goRTWGAdd(w, n)
		var woken atomic.Int32
		var started sync.WaitGroup
		for i := 0; i < 3; i++ {
			started.Add(1)
			go func() {
				started.Done()
				if goRTWGWait(w) {
					woken.Add(1)
				}
			}()
		}
		started.Wait()
		for i := 0; i < n; i++ {
			go goRTWGDone(w)
		}
		deadline := time.Now().Add(10 * time.Second)
		for woken.Load() != 3 {
			if time.Now().After(deadline) {
				t.Fatalf("round %d: %d of 3 waiters woke", round, woken.Load())
			}
			runtime.Gosched()
		}
	}
	// Negative counters are fatal and leave the counter alone.
	if msg := panics(func() { goRTWGDone(w) }); !strings.Contains(msg, "go_wg_done: negative wait group counter (0 -1)") {
		t.Errorf("done on zero: %q", msg)
	}
	goRTWGAdd(w, 2)
	if msg := panics(func() { goRTWGAdd(w, -3) }); !strings.Contains(msg, "go_wg_add: negative wait group counter (2 -3)") {
		t.Errorf("add -3 on 2: %q", msg)
	}
	goRTWGAdd(w, -2)
	if !goRTWGWait(w) {
		t.Error("counter was not left at 2")
	}
	// A waiter is released by the quit.
	goRTWGAdd(w, 1)
	res := make(chan bool)
	go func() { res <- goRTWGWait(w) }()
	time.Sleep(20 * time.Millisecond)
	rt.shutdown()
	if <-res {
		t.Error("wait returned true with the counter at 1")
	}
}

func TestGoUnitOnce(t *testing.T) {
	rt := goUnitRuntime(t)
	o := goRTOnceMake(rt.id)
	var winners, ran atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			switch goRTOnceBegin(o) {
			case 1:
				winners.Add(1)
				time.Sleep(5 * time.Millisecond)
				ran.Store(1)
				goRTOnceEnd(o)
			case 0:
				if ran.Load() != 1 {
					t.Error("begin returned 0 before the initializer finished")
				}
			default:
				t.Error("begin returned -1")
			}
		}()
	}
	wg.Wait()
	if winners.Load() != 1 {
		t.Errorf("%d initializers ran", winners.Load())
	}
	if goRTOnceBegin(o) != 0 {
		t.Error("begin after done")
	}
	if msg := panics(func() { goRTOnceEnd(o) }); !strings.Contains(msg, "go_once_end") {
		t.Errorf("end without begin: %q", msg)
	}
}

// goUnitCases builds the cases of a select in heap memory: the elements and
// the case array stay where the runtime reads them.
type goUnitSelect struct {
	cases []goCase
	elems []uint64
}

func newGoUnitSelect(n int) *goUnitSelect {
	return &goUnitSelect{cases: make([]goCase, n), elems: make([]uint64, n)}
}

func (s *goUnitSelect) set(i int, ch uintptr, kind int32) {
	s.cases[i] = goCase{Chan: ch, Elem: uintptr(unsafe.Pointer(&s.elems[i])), Kind: kind}
}

func (s *goUnitSelect) run(rt *goProgramRuntime, hasDefault bool) int32 {
	r := goRTSelect(rt.id, uintptr(unsafe.Pointer(&s.cases[0])), uintptr(len(s.cases)), hasDefault)
	runtime.KeepAlive(s)
	return r
}

// The poll picks uniformly among the ready cases, and any number of cases
// works (more than the eight of the stack buffers too).
func TestGoUnitSelectPollUniform(t *testing.T) {
	rt := goUnitRuntime(t)
	for _, n := range []int{3, 12} {
		s := newGoUnitSelect(n)
		chans := make([]uintptr, n)
		for i := range chans {
			chans[i] = goRTChanMake(rt.id, 4, 1)
			s.set(i, chans[i], goCaseRecv)
		}
		ready := []int{0, n / 2, n - 1}
		counts := map[int32]int{}
		const rounds = 6000
		for r := 0; r < rounds; r++ {
			for _, i := range ready {
				s.elems[i] = uint64(100 + i)
				if !goRTChanTrySend(chans[i], uintptr(unsafe.Pointer(&s.elems[i]))) {
					t.Fatal("try_send failed")
				}
			}
			k := s.run(rt, false)
			counts[k]++
			if s.cases[k].OK != 1 || s.elems[k] != uint64(100+k) {
				t.Fatalf("n=%d: case %d: ok %d element %d", n, k, s.cases[k].OK, s.elems[k])
			}
			for _, i := range ready { // drain the ones that were not chosen
				goRTChanTryRecv(chans[i], uintptr(unsafe.Pointer(&s.elems[(i+1)%n])))
			}
		}
		for _, i := range ready {
			if got := counts[int32(i)]; got < rounds/3-rounds/10 || got > rounds/3+rounds/10 {
				t.Errorf("n=%d: case %d chosen %d of %d times: %v", n, i, got, rounds, counts)
			}
		}
		if len(counts) != len(ready) {
			t.Errorf("n=%d: a case that was not ready was chosen: %v", n, counts)
		}
		for _, h := range chans {
			goRTChanFree(h)
		}
	}
}

func TestGoUnitSelectKinds(t *testing.T) {
	rt := goUnitRuntime(t)
	s := newGoUnitSelect(4)
	full := goRTChanMake(rt.id, 4, 1)
	empty := goRTChanMake(rt.id, 4, 1)
	closed := goRTChanMake(rt.id, 4, 1)
	goRTChanClose(closed)
	one := uintptr(unsafe.Pointer(&s.elems[0]))
	goRTChanTrySend(full, one)

	// nil channel, empty receive and full send are never ready: default.
	s.set(0, 0, goCaseRecv)
	s.set(1, empty, goCaseRecv)
	s.set(2, full, goCaseSend)
	s.set(3, 0, goCaseSend)
	if k := s.run(rt, true); k != -1 {
		t.Errorf("nothing ready: %d, want -1", k)
	}
	// A closed channel is ready with ok 0 and leaves the element alone.
	s.set(1, closed, goCaseRecv)
	s.elems[1] = 77
	if k := s.run(rt, false); k != 1 || s.cases[1].OK != 0 || s.elems[1] != 77 {
		t.Errorf("closed receive: case %d ok %d element %d", k, s.cases[1].OK, s.elems[1])
	}
	// A send into a closed channel panics when it is the chosen case.
	s.set(0, closed, goCaseSend)
	if msg := panics(func() { s.set(1, 0, goCaseRecv); s.run(rt, false) }); !strings.Contains(msg, "send on closed channel") {
		t.Errorf("send on closed: %q", msg)
	}
	// Malformed cases are fatal.
	s.set(0, empty, 9)
	if msg := panics(func() { s.run(rt, true) }); !strings.Contains(msg, "case 0 has kind 9") {
		t.Errorf("bad kind: %q", msg)
	}
	s.set(0, empty, goCaseRecv)
	s.cases[0].Elem = 0
	if msg := panics(func() { s.run(rt, true) }); !strings.Contains(msg, "null element pointer") {
		t.Errorf("null element: %q", msg)
	}
}

// A blocked select is woken by a send, and by the quit (-2); with a default
// it returns -2 once the program is closing, as a ready quit beats the default.
func TestGoUnitSelectBlockAndQuit(t *testing.T) {
	rt := goUnitRuntime(t)
	a := goRTChanMake(rt.id, 16, 0)
	b := goRTChanMake(rt.id, 5, 0) // a size without a typed channel
	s := newGoUnitSelect(2)
	s.set(0, a, goCaseRecv)
	s.set(1, b, goCaseRecv)
	res := make(chan int32)
	go func() { res <- s.run(rt, false) }()
	time.Sleep(20 * time.Millisecond)
	v := make([]byte, 5)
	copy(v, "hello")
	if !goRTChanSend(b, uintptr(unsafe.Pointer(&v[0]))) {
		t.Fatal("send")
	}
	if k := <-res; k != 1 || s.cases[1].OK != 1 || string((*[5]byte)(unsafe.Pointer(&s.elems[1]))[:]) != "hello" {
		t.Errorf("woken select: case %d ok %d element %q", k, s.cases[1].OK, (*[5]byte)(unsafe.Pointer(&s.elems[1]))[:])
	}
	go func() { res <- s.run(rt, false) }()
	time.Sleep(20 * time.Millisecond)
	rt.shutdown()
	if k := <-res; k != -2 {
		t.Errorf("closing select: %d, want -2", k)
	}
	if k := s.run(rt, true); k != -2 {
		t.Errorf("closing select with default: %d, want -2", k)
	}
	if k := goRTSelect(rt.id, 0, 0, false); k != -2 {
		t.Errorf("empty select while closing: %d, want -2", k)
	}
}

// Channels of every element size move bytes intact, through the typed paths
// (0, 1, 2, 4, 8, 16, 24, 32) and the reflect one.
func TestGoUnitChannelSizes(t *testing.T) {
	rt := goUnitRuntime(t)
	for _, size := range []int{0, 1, 2, 3, 4, 7, 8, 12, 16, 17, 24, 31, 32, 33, 100} {
		h := goRTChanMake(rt.id, uintptr(size), 2)
		in, out := make([]byte, size+1), make([]byte, size+1)
		for round := 0; round < 3; round++ {
			for i := range in {
				in[i] = byte(round*37 + i*11 + 1)
				out[i] = 0
			}
			if !goRTChanTrySend(h, uintptr(unsafe.Pointer(&in[0]))) || goRTChanLen(h) != 1 {
				t.Fatalf("size %d: send, len %d", size, goRTChanLen(h))
			}
			if goRTChanTryRecv(h, uintptr(unsafe.Pointer(&out[0]))) != 1 {
				t.Fatalf("size %d: try_recv", size)
			}
			for i := 0; i < size; i++ {
				if in[i] != out[i] {
					t.Fatalf("size %d: byte %d is %d, want %d", size, i, out[i], in[i])
				}
			}
			if out[size] != 0 {
				t.Fatalf("size %d: wrote past the element", size)
			}
			// the blocking forms, with a partner goroutine
			go goRTChanSend(h, uintptr(unsafe.Pointer(&in[0])))
			for i := range out {
				out[i] = 0
			}
			if !goRTChanRecv(h, uintptr(unsafe.Pointer(&out[0]))) {
				t.Fatalf("size %d: recv", size)
			}
			for i := 0; i < size; i++ {
				if in[i] != out[i] {
					t.Fatalf("size %d round %d: blocking byte %d is %d, want %d (in %v out %v)", size, round, i, out[i], in[i], in, out)
				}
			}
		}
		goRTChanClose(h)
		if goRTChanTryRecv(h, uintptr(unsafe.Pointer(&out[0]))) != -1 || goRTChanRecv(h, uintptr(unsafe.Pointer(&out[0]))) {
			t.Errorf("size %d: closed channel", size)
		}
		goRTChanFree(h)
	}
}
