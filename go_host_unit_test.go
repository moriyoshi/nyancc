//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/moriyoshi/nyanjit/backend/execution"
)

// Tests of the host API (go_host.go) that run no generated code. The "C
// side" is the runtime's call-outs called as Go functions, on memory of the
// test, so these also run under -race and on any platform.

func hostUnitProgram(t testing.TB) *Program {
	t.Helper()
	rt := newGoProgramRuntime()
	p := &Program{goRT: rt}
	rt.program = p
	t.Cleanup(func() { rt.release() })
	return p
}

var hostEscape unsafe.Pointer

// hp is a T in heap memory: the call-outs take addresses as words, and a Go
// stack can move under a word, which C memory never does (the rule of the
// header).
func hp[T any]() *T {
	p := new(T)
	atomic.StorePointer(&hostEscape, unsafe.Pointer(p))
	return p
}

// cSend, cRecv, cTrySend and cTryRecv do what C's go_chan_send, go_chan_recv,
// go_chan_try_send and go_chan_try_recv do with the value v.
func cSend[T any](h uintptr, v T) bool {
	p := hp[T]()
	*p = v
	defer runtime.KeepAlive(p)
	return goRTChanSend(h, uintptr(unsafe.Pointer(p)))
}

func cRecv[T any](h uintptr) (T, bool) {
	p := hp[T]()
	defer runtime.KeepAlive(p)
	ok := goRTChanRecv(h, uintptr(unsafe.Pointer(p)))
	return *p, ok
}

func cTrySend[T any](h uintptr, v T) bool {
	p := hp[T]()
	*p = v
	defer runtime.KeepAlive(p)
	return goRTChanTrySend(h, uintptr(unsafe.Pointer(p)))
}

func cTryRecv[T any](h uintptr) (T, int32) {
	p := hp[T]()
	defer runtime.KeepAlive(p)
	r := goRTChanTryRecv(h, uintptr(unsafe.Pointer(p)))
	return *p, r
}

type rec12 struct{ A, B, C int32 }
type rec16 struct {
	A int64
	B float64
}
type rec8 struct {
	A uint16
	B uint8
	C bool
	D float32
}

// roundTrip sends vals from the host and receives them in C, then the
// reverse, over a channel made by MakeChan (host first) and one made by C
// (go_chan_make through the runtime) and viewed by ChanOf.
func roundTrip[T comparable](t *testing.T, vals ...T) {
	t.Helper()
	var zero T
	size := int(unsafe.Sizeof(zero))
	t.Run(fmt.Sprintf("%T", zero), func(t *testing.T) {
		p := hostUnitProgram(t)
		ch, err := MakeChan[T](p, len(vals))
		if err != nil {
			t.Fatal(err)
		}
		if ch.Cap() != len(vals) || ch.Len() != 0 {
			t.Fatalf("cap %d len %d", ch.Cap(), ch.Len())
		}
		if got := int(goRTChanCap(ch.Handle())); got != len(vals) {
			t.Fatalf("C cap %d", got)
		}
		for _, v := range vals {
			if err := ch.Send(v); err != nil {
				t.Fatal(err)
			}
		}
		if int(goRTChanLen(ch.Handle())) != len(vals) {
			t.Fatalf("C len %d", goRTChanLen(ch.Handle()))
		}
		for i, v := range vals {
			if got, ok := cRecv[T](ch.Handle()); !ok || got != v {
				t.Fatalf("C received %v, want %v (%d)", got, v, i)
			}
		}
		// C to host on the same channel.
		for _, v := range vals {
			if !cTrySend(ch.Handle(), v) {
				t.Fatal("C try_send failed")
			}
		}
		if ch.Len() != len(vals) {
			t.Fatalf("len %d", ch.Len())
		}
		for i, v := range vals {
			got, ok := ch.Recv()
			if !ok || got != v {
				t.Fatalf("host received %v %v, want %v (%d)", got, ok, v, i)
			}
		}
		// A channel that C made, viewed by the host.
		h := goRTChanMake(p.goRT.id, uintptr(size), 1)
		cc, err := ChanOf[T](p, h)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range vals {
			if !cTrySend(h, v) {
				t.Fatal("C try_send failed")
			}
			if got, ready, ok := cc.TryRecv(); !ready || !ok || got != v {
				t.Fatalf("TryRecv %v %v %v, want %v", got, ready, ok, v)
			}
			if err := cc.Send(v); err != nil {
				t.Fatal(err)
			}
			if got, r := cTryRecv[T](h); r != 1 || got != v {
				t.Fatalf("C try_recv %v want %v", got, v)
			}
		}
		// The Go channel is the same one.
		cc.Chan() <- vals[0]
		if got, ok := cRecv[T](h); !ok || got != vals[0] {
			t.Fatalf("through Chan(): %v", got)
		}
		if _, ready, _ := cc.TryRecv(); ready {
			t.Fatal("TryRecv ready on an empty channel")
		}
		goRTChanClose(h)
		if _, ready, ok := cc.TryRecv(); !ready || ok {
			t.Fatalf("closed by C: ready %v ok %v", ready, ok)
		}
		if _, ok := cc.Recv(); ok {
			t.Fatal("Recv on a closed channel")
		}
		if err := cc.Send(vals[0]); !errors.Is(err, ErrChanClosed) {
			t.Fatalf("Send on closed: %v", err)
		}
		if err := cc.Close(); !errors.Is(err, ErrChanClosed) {
			t.Fatalf("second close: %v", err)
		}
	})
}

func TestHostRoundTripSizes(t *testing.T) {
	roundTrip[uint8](t, 1, 2, 255)
	roundTrip[int8](t, -1, 5)
	roundTrip[uint16](t, 1, 65535)
	roundTrip[uint32](t, 7, 1<<31)
	roundTrip[float32](t, 1.5, -2)
	roundTrip[int64](t, -1, 1<<62)
	roundTrip[float64](t, 3.25, -1e300)
	roundTrip[complex64](t, 1+2i)
	roundTrip[rec8](t, rec8{1, 2, true, 3.5}, rec8{9, 8, false, -1})
	roundTrip[[12]byte](t, [12]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12})
	roundTrip[rec12](t, rec12{1, -2, 3}, rec12{4, 5, 6})
	roundTrip[rec16](t, rec16{1, 2.5}, rec16{-7, 0})
	roundTrip[complex128](t, 1+2i, 3-4i)
	roundTrip[[24]byte](t, [24]byte{1}, [24]byte{23: 9})
	roundTrip[[3]rec8](t, [3]rec8{{1, 2, true, 3}}, [3]rec8{})
	roundTrip[[32]byte](t, [32]byte{31: 1})
	roundTrip[[100]byte](t, [100]byte{99: 7})
	roundTrip[[4]int64](t, [4]int64{1, 2, 3, 4})
	roundTrip[struct{}](t, struct{}{}, struct{}{})
	roundTrip[uintptr](t, 1, 2)
	roundTrip[int](t, -5, 5)
	roundTrip[[65535]byte](t, [65535]byte{65534: 1})
}

func TestHostElementRejected(t *testing.T) {
	p := hostUnitProgram(t)
	type withPtr struct {
		A int
		B *int
	}
	reject := func(name string, f func() error, want string) {
		t.Helper()
		err := f()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want an error naming %q", name, err, want)
		}
	}
	reject("string", func() error { _, err := MakeChan[string](p, 1); return err }, "string")
	reject("slice", func() error { _, err := MakeChan[[]byte](p, 1); return err }, "slice")
	reject("map", func() error { _, err := MakeChan[map[int]int](p, 1); return err }, "map")
	reject("pointer", func() error { _, err := MakeChan[*int](p, 1); return err }, "ptr")
	reject("unsafe.Pointer", func() error { _, err := MakeChan[unsafe.Pointer](p, 1); return err }, "unsafe.Pointer")
	reject("interface", func() error { _, err := MakeChan[any](p, 1); return err }, "interface")
	reject("error", func() error { _, err := MakeChan[error](p, 1); return err }, "interface")
	reject("func", func() error { _, err := MakeChan[func()](p, 1); return err }, "func")
	reject("chan", func() error { _, err := MakeChan[chan int](p, 1); return err }, "chan")
	reject("struct with pointer", func() error { _, err := MakeChan[withPtr](p, 1); return err }, "ptr")
	reject("array of strings", func() error { _, err := MakeChan[[2]string](p, 1); return err }, "string")
	reject("register", func() error { _, err := RegisterChan(p, make(chan string)); return err }, "string")
	reject("of", func() error { _, err := ChanOf[string](p, 1); return err }, "string")
	reject("nil channel", func() error { _, err := RegisterChan[int](p, nil); return err }, "nil")
	reject("negative capacity", func() error { _, err := MakeChan[int](p, -1); return err }, "capacity")
	reject("huge capacity", func() error { _, err := p.NewChan(4, 1<<30); return err }, "capacity")
	reject("size", func() error { _, err := p.NewChan(65536, 0); return err }, "65,535")
	reject("negative size", func() error { _, err := p.NewChan(-1, 0); return err }, "size")
	if n := liveObjects(p.goRT); n != 0 {
		t.Errorf("%d objects left behind by refused calls", n)
	}
}

func liveObjects(rt *goProgramRuntime) int {
	goTable.mu.Lock()
	defer goTable.mu.Unlock()
	n := 0
	for o := rt.head; o != nil; o = o.next {
		n++
	}
	return n
}

func TestHostHandleErrors(t *testing.T) {
	p := hostUnitProgram(t)
	q := hostUnitProgram(t)
	h, err := p.NewChan(4, 1)
	if err != nil {
		t.Fatal(err)
	}
	wg, err := p.NewWaitGroup()
	if err != nil {
		t.Fatal(err)
	}
	mu, err := p.NewMutex()
	if err != nil {
		t.Fatal(err)
	}
	bad := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, ErrInvalidHandle) {
			t.Errorf("%s: %v, want ErrInvalidHandle", what, err)
		}
	}
	_, err = ChanOf[uint64](p, h)
	bad("wrong size", err)
	if err == nil || !strings.Contains(err.Error(), "4-byte") {
		t.Errorf("size error text: %v", err)
	}
	_, err = ChanOf[uint32](q, h)
	bad("foreign program", err)
	_, err = ChanOf[uint32](p, 0)
	bad("zero", err)
	_, err = ChanOf[uint32](p, 0xdeadbeef)
	bad("invented", err)
	_, err = ChanOf[uint32](p, wg.Handle())
	bad("wait group as channel", err)
	_, err = p.WaitGroup(h)
	bad("channel as wait group", err)
	_, err = p.WaitGroup(mu.Handle())
	bad("mutex as wait group", err)
	_, err = p.Mutex(wg.Handle())
	bad("wait group as mutex", err)
	_, err = q.Mutex(mu.Handle())
	bad("foreign mutex", err)

	c, err := ChanOf[uint32](p, h)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Free(); err != nil {
		t.Fatal(err)
	}
	bad("free twice", c.Free())
	_, err = ChanOf[uint32](p, h)
	bad("stale", err)
	// The handle's slot is reused with another generation: the old handle
	// stays invalid.
	h2, _ := p.NewChan(4, 1)
	if h2 == h {
		t.Error("handle reused with the same generation")
	}
	_, err = ChanOf[uint32](p, h)
	bad("stale after reuse", err)
	// A freed channel is still a working Go channel.
	if err := c.Send(1); err != nil {
		t.Errorf("send on freed handle's channel: %v", err)
	}

	bad("wait group freed", func() error { w, _ := p.NewWaitGroup(); w.Free(); return w.Wait() }())
	bad("mutex freed", func() error { m, _ := p.NewMutex(); m.Free(); return m.Lock() }())
	bad("mutex freed unlock", func() error { m, _ := p.NewMutex(); m.Free(); return m.Unlock() }())
	bad("mutex freed trylock", func() error { m, _ := p.NewMutex(); m.Free(); _, err := m.TryLock(); return err }())
	bad("wg freed add", func() error { w, _ := p.NewWaitGroup(); w.Free(); return w.Add(1) }())
	// Misuse that the C side calls fatal is an error here.
	if err := wg.Add(-1); err == nil || !strings.Contains(err.Error(), "negative") {
		t.Errorf("negative counter: %v", err)
	}
	if err := wg.Done(); err == nil {
		t.Error("Done at zero")
	}
	if err := mu.Unlock(); err == nil || !strings.Contains(err.Error(), "unlocked") {
		t.Errorf("unlock of unlocked: %v", err)
	}
	// No runtime, nil program, closed program.
	bare := &Program{}
	if _, err := bare.NewChan(4, 0); err == nil || !strings.Contains(err.Error(), "<nyancc/go.h>") {
		t.Errorf("program without the header: %v", err)
	}
	var nilp *Program
	if _, err := nilp.NewChan(4, 0); !errors.Is(err, execution.ErrClosed) {
		t.Errorf("nil program: %v", err)
	}
	if bare.Closing() != nil || nilp.Closing() != nil {
		t.Error("Closing of a program without runtime is not nil")
	}
	q.goRT.shutdown()
	if _, err := q.NewChan(4, 0); !errors.Is(err, execution.ErrClosed) {
		t.Errorf("closing program: %v", err)
	}
	if _, err := MakeChan[int](q, 1); !errors.Is(err, execution.ErrClosed) {
		t.Errorf("MakeChan on closing program: %v", err)
	}
}

// The handle of a program that was closed is invalid, its Go channel keeps
// working, and nothing is left in the table.
func TestHostCloseFreesHostObjects(t *testing.T) {
	rt := newGoProgramRuntime()
	p := &Program{goRT: rt}
	rt.program = p
	c, _ := MakeChan[int32](p, 2)
	reg, _ := RegisterChan(p, make(chan float32, 1))
	h, _ := p.NewChan(12, 0)
	wg, _ := p.NewWaitGroup()
	mu, _ := p.NewMutex()
	if n := liveObjects(rt); n != 5 {
		t.Fatalf("%d objects", n)
	}
	rt.release()
	if n := liveObjects(rt); n != 0 {
		t.Errorf("%d objects after release", n)
	}
	for _, hh := range []uintptr{c.Handle(), reg.Handle(), h, wg.Handle(), mu.Handle()} {
		if msg := panics(func() { goLookupAny(hh) }); !strings.Contains(msg, "invalid channel handle") {
			t.Errorf("handle %#x after Close: %q", hh, msg)
		}
	}
	// The host's own channel still works as a Go channel.
	c.Chan() <- 5
	if v, ok := c.Recv(); !ok || v != 5 {
		t.Errorf("after close: %v %v", v, ok)
	}
	if err := c.Send(1); !errors.Is(err, execution.ErrClosed) && err != nil {
		// Buffered with room: the first attempt succeeds even while closing.
		t.Errorf("send with room while closing: %v", err)
	}
}

// RegisterChan: a channel of the host, used by C by its handle, and the same
// channel for the host.
func TestHostRegisterSharesChannel(t *testing.T) {
	p := hostUnitProgram(t)
	own := make(chan rec12, 3)
	own <- rec12{1, 2, 3}
	c, err := RegisterChan(p, own)
	if err != nil {
		t.Fatal(err)
	}
	if c.Chan() != own {
		t.Error("Chan() is not the channel that was registered")
	}
	if goRTChanLen(c.Handle()) != 1 || goRTChanCap(c.Handle()) != 3 {
		t.Errorf("C sees len %d cap %d", goRTChanLen(c.Handle()), goRTChanCap(c.Handle()))
	}
	if got, ok := cRecv[rec12](c.Handle()); !ok || got != (rec12{1, 2, 3}) {
		t.Errorf("C received %v", got)
	}
	v := rec12{7, 8, 9}
	if !cSend(c.Handle(), v) {
		t.Fatal("C send")
	}
	if r := <-own; r != v {
		t.Errorf("host ranged %v", r)
	}
	// Another viewing of the same handle is the same channel.
	d, err := ChanOf[[12]byte](p, c.Handle())
	if err != nil {
		t.Fatal(err)
	}
	own <- rec12{0x01020304, 0, 0}
	b, ok := d.Recv()
	if !ok || *(*int32)(unsafe.Pointer(&b[0])) != 0x01020304 {
		t.Errorf("byte view %v %v", b, ok)
	}
	// Registering twice: two handles; freeing one leaves the other.
	c2, err := RegisterChan(p, own)
	if err != nil || c2.Handle() == c.Handle() {
		t.Fatalf("second registration: %v %#x", err, c2.Handle())
	}
	if err := c.Free(); err != nil {
		t.Fatal(err)
	}
	if _, err := ChanOf[rec12](p, c2.Handle()); err != nil {
		t.Error(err)
	}
	// Close from C closes the host's channel.
	goRTChanClose(c2.Handle())
	if _, ok := <-own; ok {
		t.Error("host channel not closed by C")
	}
	// A channel of a direction-restricted type is not accepted by the
	// compiler: nothing to test.
}

// A select in Go over channels that C made, and a select in the runtime (C's
// go_select) over channels that the host made.
func TestHostSelectBothWays(t *testing.T) {
	p := hostUnitProgram(t)
	hc := goRTChanMake(p.goRT.id, 8, 1) // made by "C"
	fromC, err := ChanOf[int64](p, hc)
	if err != nil {
		t.Fatal(err)
	}
	hostCh, err := MakeChan[int32](p, 1)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(20 * time.Millisecond)
		cSend(hc, int64(77))
	}()
	select {
	case v := <-fromC.Chan():
		if v != 77 {
			t.Errorf("select received %d", v)
		}
	case <-hostCh.Chan():
		t.Error("host channel ready")
	case <-time.After(10 * time.Second):
		t.Fatal("timeout")
	}
	// The runtime's select: two cases on host channels, one ready.
	cases := []goCase{
		{Chan: hostCh.Handle(), Kind: goCaseRecv},
		{Chan: hc, Kind: goCaseRecv},
	}
	e32, e64 := hp[int32](), hp[int64]()
	cases[0].Elem = uintptr(unsafe.Pointer(e32))
	cases[1].Elem = uintptr(unsafe.Pointer(e64))
	defer runtime.KeepAlive(e32)
	defer runtime.KeepAlive(e64)
	cp := hp[[2]goCase]()
	*cp = [2]goCase(cases)
	cases = cp[:]
	go func() {
		time.Sleep(20 * time.Millisecond)
		hostCh.Send(-5)
	}()
	var chosen int32
	within(t, 10*time.Second, "select", func() {
		chosen = goRTSelect(p.goRT.id, uintptr(unsafe.Pointer(cp)), 2, false)
	})
	if chosen != 0 || cases[0].OK != 1 || *e32 != -5 {
		t.Errorf("select: chosen %d ok %d value %d", chosen, cases[0].OK, *e32)
	}
	// Closing a host channel is seen by the select as a closed case.
	hostCh.Close()
	chosen = goRTSelect(p.goRT.id, uintptr(unsafe.Pointer(cp)), 2, false)
	if chosen != 0 || cases[0].OK != 0 {
		t.Errorf("closed: chosen %d ok %d", chosen, cases[0].OK)
	}
}

// WaitGroup and Mutex from both sides.
func TestHostSyncObjects(t *testing.T) {
	p := hostUnitProgram(t)
	cwg := goRTWGMake(p.goRT.id)
	wg, err := p.WaitGroup(cwg)
	if err != nil {
		t.Fatal(err)
	}
	if err := wg.Add(3); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		go func() { time.Sleep(10 * time.Millisecond); goRTWGDone(cwg) }()
	}
	within(t, 10*time.Second, "wait", func() {
		if err := wg.Wait(); err != nil {
			t.Error(err)
		}
	})
	// The reverse: the host finishes, C waits.
	hw, _ := p.NewWaitGroup()
	hw.Add(2)
	done := make(chan bool, 1)
	go func() { done <- goRTWGWait(hw.Handle()) }()
	select {
	case <-done:
		t.Fatal("C wait returned early")
	case <-time.After(20 * time.Millisecond):
	}
	hw.Done()
	hw.Done()
	if ok := <-done; !ok {
		t.Error("wait returned false")
	}

	m, _ := p.NewMutex()
	var inside atomic.Int32
	counter := 0
	var g sync.WaitGroup
	for w := 0; w < 4; w++ {
		for side := 0; side < 2; side++ {
			g.Add(1)
			go func() {
				defer g.Done()
				for i := 0; i < 1000; i++ {
					if side == 0 {
						if err := m.Lock(); err != nil {
							t.Error(err)
							return
						}
					} else if !goRTMutexLock(m.Handle()) {
						t.Error("C lock")
						return
					}
					if inside.Add(1) != 1 {
						t.Error("two inside")
					}
					counter++
					inside.Add(-1)
					if side == 0 {
						m.Unlock()
					} else {
						goRTMutexUnlock(m.Handle())
					}
				}
			}()
		}
	}
	g.Wait()
	if counter != 8000 {
		t.Errorf("counter %d", counter)
	}
	if ok, err := m.TryLock(); !ok || err != nil {
		t.Errorf("TryLock free: %v %v", ok, err)
	}
	if ok, _ := m.TryLock(); ok {
		t.Error("TryLock held")
	}
	m.Unlock()
}

// Close (the quit channel) releases host goroutines blocked in every
// blocking method, and C-side operations on host channels.
func TestHostCloseReleasesBlocked(t *testing.T) {
	before := runtime.NumGoroutine()
	rt := newGoProgramRuntime()
	p := &Program{goRT: rt}
	rt.program = p
	unbuf, _ := MakeChan[int32](p, 0)
	unbuf2, _ := MakeChan[int32](p, 0)
	unbuf3, _ := MakeChan[int32](p, 0)
	unbuf4, _ := MakeChan[int32](p, 0)
	full, _ := MakeChan[int32](p, 1)
	full.Send(1)
	wg, _ := p.NewWaitGroup()
	wg.Add(1)
	mu, _ := p.NewMutex()
	mu.Lock()
	var released atomic.Int32
	var wgs sync.WaitGroup
	idx := 0
	run := func(f func() bool) {
		wgs.Add(1)
		idx++
		id := idx
		go func() {
			defer wgs.Done()
			if f() {
				released.Add(1)
			} else {
				t.Errorf("blocked operation %d was not released correctly", id)
			}
		}()
	}
	run(func() bool { _, ok := unbuf.Recv(); return !ok })
	run(func() bool { return errors.Is(unbuf2.Send(1), execution.ErrClosed) })
	run(func() bool { return errors.Is(full.Send(2), execution.ErrClosed) })
	run(func() bool { return errors.Is(wg.Wait(), execution.ErrClosed) })
	run(func() bool { return errors.Is(mu.Lock(), execution.ErrClosed) })
	run(func() bool { _, ok := cRecv[int32](unbuf3.Handle()); return !ok })
	run(func() bool { return !cSend(unbuf4.Handle(), int32(3)) })
	run(func() bool {
		select {
		case <-p.Closing():
			return true
		case <-unbuf.Chan():
			return false
		}
	})
	time.Sleep(50 * time.Millisecond)
	if released.Load() != 0 {
		t.Fatal("released before Close")
	}
	rt.release()
	within(t, 10*time.Second, "release", wgs.Wait)
	if released.Load() != 8 {
		t.Errorf("%d of 8 released", released.Load())
	}
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > before {
		t.Errorf("goroutines %d before, %d after", before, n)
	}
}

// Handles, channels and goroutines survive a garbage collection and a stack
// growth: a host goroutine that blocks deep in a recursion on a shared
// channel, with the collector running.
func TestHostGCAndStackGrowth(t *testing.T) {
	p := hostUnitProgram(t)
	c, _ := MakeChan[rec16](p, 0)
	var grow func(n int, buf [64]byte) rec16
	grow = func(n int, buf [64]byte) rec16 {
		if n == 0 {
			v, _ := c.Recv()
			return v
		}
		buf[n%64] = byte(n)
		r := grow(n-1, buf)
		r.A += int64(buf[n%64]-byte(n)) + 1
		return r
	}
	res := make(chan rec16, 1)
	go func() { res <- grow(500, [64]byte{}) }()
	for i := 0; i < 5; i++ {
		runtime.GC()
		time.Sleep(5 * time.Millisecond)
	}
	v := rec16{A: 1000, B: 2.5}
	if !cSend(c.Handle(), v) {
		t.Fatal("send")
	}
	select {
	case r := <-res:
		if r.B != 2.5 || r.A != 1000+500 {
			t.Errorf("result %v", r)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timeout")
	}
	// A buffer full of elements across collections.
	b, _ := MakeChan[rec16](p, 1000)
	for i := 0; i < 1000; i++ {
		b.Send(rec16{int64(i), float64(i)})
		if i%100 == 0 {
			runtime.GC()
		}
	}
	for i := 0; i < 1000; i++ {
		if v, ok := cRecv[rec16](b.Handle()); !ok || v.A != int64(i) || v.B != float64(i) {
			t.Fatalf("element %d: %v", i, v)
		}
	}
}

// Many host and "C" goroutines on shared channels, with one and four
// procs: nothing is lost or duplicated.
func TestHostStress(t *testing.T) {
	for _, procs := range []int{1, 4} {
		t.Run(fmt.Sprintf("procs%d", procs), func(t *testing.T) {
			old := runtime.GOMAXPROCS(procs)
			defer runtime.GOMAXPROCS(old)
			p := hostUnitProgram(t)
			for _, capacity := range []int{0, 7} {
				in, _ := MakeChan[int64](p, capacity)
				out, _ := MakeChan[rec12](p, capacity)
				const producers, consumers, perProducer = 4, 4, 2000
				var cw sync.WaitGroup
				for c := 0; c < consumers; c++ {
					cw.Add(1)
					go func(c int) { // the "C" workers
						defer cw.Done()
						for {
							v, ok := cRecv[int64](in.Handle())
							if !ok {
								return
							}
							r := rec12{int32(v), int32(v % 7), int32(c)}
							if !cSend(out.Handle(), r) {
								return
							}
						}
					}(c)
				}
				var pw sync.WaitGroup
				for pr := 0; pr < producers; pr++ {
					pw.Add(1)
					go func(pr int) {
						defer pw.Done()
						for i := 0; i < perProducer; i++ {
							if err := in.Send(int64(pr*perProducer + i)); err != nil {
								t.Error(err)
								return
							}
						}
					}(pr)
				}
				go func() { pw.Wait(); in.Close() }()
				go func() { cw.Wait(); out.Close() }()
				seen := make([]bool, producers*perProducer)
				n := 0
				within(t, 60*time.Second, "stress", func() {
					for {
						r, ok := out.Recv()
						if !ok {
							return
						}
						if r.B != r.A%7 || seen[r.A] {
							t.Errorf("bad or duplicate %v", r)
							return
						}
						seen[r.A] = true
						n++
					}
				})
				if n != producers*perProducer {
					t.Errorf("capacity %d: %d of %d values", capacity, n, producers*perProducer)
				}
			}
		})
	}
}
