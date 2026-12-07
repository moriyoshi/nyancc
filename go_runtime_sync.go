package nyancc

// select, timers, wait groups, mutexes and once of <nyancc/go.h>
// (docs/GOROUTINES.md): the second half of the runtime of go_runtime.go. The
// objects live in the same handle table as the channels, with the same
// generation check, and a program's Close releases the ones that are left.
//
// Every blocking operation here waits together with the program's quit
// channel and returns false (or -2, or -1 for go_once_begin) when the program
// is closing, as the channel operations do. An operation that does not have
// to wait (a free mutex, a counter that is zero, a ready case) succeeds even
// while the program is closing.

import (
	"math/rand/v2"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

// goCase is go_case of the header: the layout is the C struct's
// (unsigned long, void *, int, int).
type goCase struct {
	Chan uintptr
	Elem uintptr
	Kind int32
	OK   int32
}

const (
	goCaseSend = 1
	goCaseRecv = 2
	// goSelectMaxCases is reflect.Select's limit (65,536) less the two cases
	// that the runtime adds, the quit channel and the default.
	goSelectMaxCases = 1<<16 - 2
)

// goRTSelect is go_select: it chooses among the ready cases uniformly at
// random, as Go's select does (reflect.Select), and returns the index of the
// case, -1 for the default and -2 when the program is closing. A case with
// handle 0 is never ready. The result of a receive is in the case's ok field
// (false: the channel is closed and drained, the element is untouched).
//
// A select first polls its cases without blocking, in a random order (a
// uniform choice among the ready ones, as the ready set is the same in any
// order), through the typed channels; only a select that has to wait goes to
// reflect.Select, which also watches the quit channel.
func goRTSelect(program, casesPtr, n uintptr, hasDefault bool) int32 {
	rt := goProgramOf(program)
	if n > goSelectMaxCases {
		goFatal("go_select: %d cases; at most %d", n, goSelectMaxCases)
	}
	if n > 0 && casesPtr == 0 {
		goFatal("go_select: the cases pointer is null")
	}
	var objs [8]*goObject
	objects := objs[:0]
	if int(n) > len(objs) {
		objects = make([]*goObject, 0, n)
	}
	cases := unsafe.Slice((*goCase)(goPtr(casesPtr)), n)
	for i := range cases {
		cs := &cases[i]
		cs.OK = 0
		if cs.Kind != goCaseSend && cs.Kind != goCaseRecv {
			goFatal("go_select: case %d has kind %d; use GO_SEND_CASE or GO_RECV_CASE", i, cs.Kind)
		}
		if cs.Chan == 0 {
			// A zero Chan is never ready (Go's nil channel).
			objects = append(objects, nil)
			continue
		}
		c := goLookup(cs.Chan)
		objects = append(objects, c)
		if c.size > 0 && cs.Elem == 0 {
			goFatal("go_select: case %d has a null element pointer", i)
		}
	}
	if chosen := goSelectPoll(cases, objects); chosen >= 0 {
		return chosen
	}
	if hasDefault {
		if rt.closing.Load() {
			return -2 // the quit channel is ready, and a ready case beats the default
		}
		return -1
	}
	if n == 0 {
		<-rt.quit
		return -2
	}
	return goSelectBlock(rt, cases, objects)
}

// goSelectPoll tries the cases once, in a uniformly random order, and returns
// the index of the first that is ready (performed), or -1.
func goSelectPoll(cases []goCase, objects []*goObject) int32 {
	var order [8]uint8
	var perm []uint16
	n := len(cases)
	if n <= len(order) {
		for i := 0; i < n; i++ {
			order[i] = uint8(i)
		}
	} else {
		perm = make([]uint16, n)
		for i := range perm {
			perm[i] = uint16(i)
		}
	}
	// Fisher-Yates, lazily: a case is drawn from the rest only when the ones
	// before it were not ready.
	for i := 0; i < n; i++ {
		j := i + int(rand.Uint32N(uint32(n-i)))
		var k int
		if perm == nil {
			order[i], order[j] = order[j], order[i]
			k = int(order[i])
		} else {
			perm[i], perm[j] = perm[j], perm[i]
			k = int(perm[i])
		}
		c := objects[k]
		if c == nil {
			continue
		}
		cs := &cases[k]
		if cs.Kind == goCaseSend {
			if c.trySend(cs.Elem) {
				cs.OK = 1
				return int32(k)
			}
		} else if r := c.tryRecv(cs.Elem); r != 0 {
			if r > 0 {
				cs.OK = 1
			}
			return int32(k)
		}
	}
	return -1
}

// goSelectBlock waits for a case or for the quit channel in reflect.Select.
func goSelectBlock(rt *goProgramRuntime, cases []goCase, objects []*goObject) int32 {
	n := len(cases)
	var buf [8]reflect.SelectCase
	sel := buf[:0]
	if n+2 > len(buf) {
		sel = make([]reflect.SelectCase, 0, n+2)
	}
	for i := range cases {
		cs := &cases[i]
		c := objects[i]
		if c == nil {
			sel = append(sel, reflect.SelectCase{Dir: reflect.SelectRecv})
			continue
		}
		if cs.Kind == goCaseSend {
			v := reflect.Zero(c.elemType())
			if c.size > 0 {
				v = reflect.NewAt(c.elemType(), goPtr(cs.Elem)).Elem()
			}
			sel = append(sel, reflect.SelectCase{Dir: reflect.SelectSend, Chan: c.value(), Send: v})
		} else {
			sel = append(sel, reflect.SelectCase{Dir: reflect.SelectRecv, Chan: c.value()})
		}
	}
	sel = append(sel, reflect.SelectCase{Dir: reflect.SelectRecv, Chan: rt.quitValue})
	chosen, got, ok := reflect.Select(sel)
	if chosen == n {
		return -2
	}
	cs := &cases[chosen]
	if cs.Kind == goCaseSend {
		cs.OK = 1
		return int32(chosen)
	}
	if ok {
		cs.OK = 1
		if c := objects[chosen]; c.size > 0 {
			reflect.NewAt(c.elemType(), goPtr(cs.Elem)).Elem().Set(got)
		}
	}
	return int32(chosen)
}

// goEpoch is the zero of go_now_ns and of the times that timer channels
// carry.
var goEpoch = time.Now()

func goNow() int64 { return int64(time.Since(goEpoch)) }

func goRTNowNS() int64 { return goNow() }

func goRTYield() { runtime.Gosched() }

// goRTSleepNS is go_sleep_ns: false when the program is closing (it does not
// sleep the rest of the time).
func goRTSleepNS(program uintptr, ns int64) bool {
	rt := goProgramOf(program)
	if ns <= 0 {
		return !rt.closing.Load()
	}
	t := time.NewTimer(time.Duration(ns))
	select {
	case <-t.C:
		return true
	case <-rt.quit:
		t.Stop()
		return false
	}
}

// goTimer is the Go timer behind the channel of go_after or go_tick.
type goTimer struct {
	mu      sync.Mutex
	t       *time.Timer
	period  time.Duration // 0: fires once
	next    time.Time
	stopped bool
}

// stop stops the timer and reports whether it was still pending.
func (tm *goTimer) stop() bool {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	was := !tm.stopped
	tm.stopped = true
	pending := tm.t.Stop()
	if tm.period > 0 {
		return was
	}
	return pending
}

func (o *goObject) stopTimer() {
	if o.timer != nil {
		o.timer.stop()
	}
}

// goNewTimerChan makes the 8-byte channel of capacity 1 that a timer sends
// the time (go_now_ns) on; a tick that finds the channel full is dropped, as
// Go's ticker does.
func goNewTimerChan(program uintptr, d, period time.Duration) uintptr {
	h := goRTChanMake(program, 8, 1)
	o := goLookup(h)
	tm := &goTimer{period: period}
	o.timer = tm
	ch := o.ch.(chan uint64)
	fire := func() {
		select {
		case ch <- uint64(goNow()):
		default:
		}
	}
	tm.mu.Lock()
	defer tm.mu.Unlock()
	if period == 0 {
		tm.t = time.AfterFunc(d, fire)
		return h
	}
	tm.next = time.Now().Add(d)
	tm.t = time.AfterFunc(d, func() {
		fire()
		tm.mu.Lock()
		defer tm.mu.Unlock()
		if tm.stopped {
			return
		}
		tm.next = tm.next.Add(tm.period)
		wait := time.Until(tm.next)
		if wait < 0 { // missed ticks are skipped
			tm.next = time.Now().Add(tm.period)
			wait = tm.period
		}
		tm.t.Reset(wait)
	})
	return h
}

// goRTAfter is go_after: a channel that receives the time once, ns from now.
func goRTAfter(program uintptr, ns int64) uintptr {
	return goNewTimerChan(program, time.Duration(max(ns, 0)), 0)
}

// goRTTick is go_tick: a channel that receives the time every ns.
func goRTTick(program uintptr, ns int64) uintptr {
	if ns <= 0 {
		goFatal("go_tick: the period %d is not positive", ns)
	}
	return goNewTimerChan(program, time.Duration(ns), time.Duration(ns))
}

// goRTTimerStop is go_timer_stop: true if the timer was still pending.
func goRTTimerStop(h uintptr) bool {
	o := goLookup(h)
	if o.timer == nil {
		goFatal("go_timer_stop: channel %#x is not a timer channel (go_after, go_tick)", h)
	}
	return o.timer.stop()
}

// goFree is go_wg_free, go_mutex_free and go_once_free.
func goFree(h uintptr, kind goKind) {
	goTableRemove(goLookupKind(h, kind))
}

// goNewObject makes an object of a kind other than channel.
func goNewObject(program uintptr, o *goObject) uintptr {
	o.rt = goProgramOf(program)
	return goTableAdd(o)
}

// goWaitGroup is a sync.WaitGroup whose wait also watches the quit channel.
// The counter is atomic, so that add and done take no lock unless a goroutine
// waits.
type goWaitGroup struct {
	n       atomic.Int64
	waiting atomic.Bool // a waiter has made zero; the adder that reaches 0 closes it
	mu      sync.Mutex
	zero    chan struct{} // closed when n returns to 0 with waiters; nil without
}

func goRTWGMake(program uintptr) uintptr {
	return goNewObject(program, &goObject{kind: goKindWaitGroup, data: &goWaitGroup{}})
}

// add changes the counter by d, which must not make it negative (fatal, the
// counter untouched), and wakes the waiters when it reaches zero.
func (w *goWaitGroup) add(d int64, fn string) {
	if d >= 0 {
		// The counter cannot go negative, nor reach zero with waiters (they
		// wait only on a positive one).
		w.n.Add(d)
		return
	}
	for {
		n := w.n.Load()
		if n+d < 0 {
			goFatal("%s: negative wait group counter (%d %+d)", fn, n, d)
		}
		if w.n.CompareAndSwap(n, n+d) {
			if n+d == 0 && w.waiting.Load() {
				w.mu.Lock()
				w.wake()
				w.mu.Unlock()
			}
			return
		}
	}
}

// wake releases the waiters; w.mu is held.
func (w *goWaitGroup) wake() {
	if w.zero != nil {
		close(w.zero)
		w.zero = nil
	}
	w.waiting.Store(false)
}

func goRTWGAdd(h uintptr, delta int) {
	goLookupKind(h, goKindWaitGroup).data.(*goWaitGroup).add(int64(delta), "go_wg_add")
}

func goRTWGDone(h uintptr) {
	goLookupKind(h, goKindWaitGroup).data.(*goWaitGroup).add(-1, "go_wg_done")
}

// goRTWGWait is go_wg_wait: true once the counter is zero, false if the
// program is closing first.
func goRTWGWait(h uintptr) bool {
	o := goLookupKind(h, goKindWaitGroup)
	w := o.data.(*goWaitGroup)
	if w.n.Load() == 0 {
		return true
	}
	w.mu.Lock()
	if w.zero == nil {
		w.zero = make(chan struct{})
	}
	zero := w.zero
	w.waiting.Store(true)
	// An adder that reached zero before waiting was set did not wake anyone.
	if w.n.Load() == 0 {
		w.wake()
		w.mu.Unlock()
		return true
	}
	w.mu.Unlock()
	select {
	case <-zero:
		return true
	case <-o.rt.quit:
		return false
	}
}

func goRTWGFree(h uintptr) { goFree(h, goKindWaitGroup) }

// goMutex is a lock word with a queue of waiters for the contended case, so
// that the lock can also watch the quit channel. Any goroutine may unlock, as
// with sync.Mutex. An unlock wakes the first waiter, which competes for the
// lock again (no hand-off, no promised order).
type goMutex struct {
	locked  atomic.Bool
	waiting atomic.Int32 // len(queue), changed under mu
	mu      sync.Mutex
	queue   []chan struct{}
}

func goRTMutexMake(program uintptr) uintptr {
	return goNewObject(program, &goObject{kind: goKindMutex, data: &goMutex{}})
}

// goRTMutexLock is go_mutex_lock: true when the lock is held, false if the
// program is closing before it could be taken.
func goRTMutexLock(h uintptr) bool {
	o := goLookupKind(h, goKindMutex)
	m := o.data.(*goMutex)
	if m.locked.CompareAndSwap(false, true) {
		return true
	}
	return m.lockSlow(o.rt.quit)
}

func (m *goMutex) lockSlow(quit <-chan struct{}) bool {
	// Spin briefly: a critical section is usually shorter than a park.
	for i := 0; i < 4; i++ {
		if !m.locked.Load() && m.locked.CompareAndSwap(false, true) {
			return true
		}
		runtime.Gosched()
	}
	for {
		wake := make(chan struct{}, 1)
		m.mu.Lock()
		// Count the waiter before the last attempt: an unlock that stores
		// false after this either is seen by the attempt or sees the count.
		m.waiting.Add(1)
		m.queue = append(m.queue, wake)
		if m.locked.CompareAndSwap(false, true) {
			m.dequeueLocked(wake)
			m.mu.Unlock()
			return true
		}
		m.mu.Unlock()
		select {
		case <-wake:
		case <-quit:
			m.mu.Lock()
			if m.dequeueLocked(wake) {
				m.mu.Unlock()
				return false
			}
			m.mu.Unlock()
			// An unlock has chosen this waiter and will wake or has woken
			// it: pass the wake on, as this goroutine will not take the lock.
			m.wakeOne()
			return false
		}
		if m.locked.CompareAndSwap(false, true) {
			return true
		}
	}
}

// dequeueLocked removes wake from the queue, reporting whether it was there.
func (m *goMutex) dequeueLocked(wake chan struct{}) bool {
	for i, q := range m.queue {
		if q == wake {
			copy(m.queue[i:], m.queue[i+1:])
			m.queue[len(m.queue)-1] = nil
			m.queue = m.queue[:len(m.queue)-1]
			m.waiting.Add(-1)
			return true
		}
	}
	return false
}

// wakeOne wakes the first waiter, if any.
func (m *goMutex) wakeOne() {
	m.mu.Lock()
	var wake chan struct{}
	if len(m.queue) > 0 {
		wake = m.queue[0]
		copy(m.queue, m.queue[1:])
		m.queue[len(m.queue)-1] = nil
		m.queue = m.queue[:len(m.queue)-1]
		m.waiting.Add(-1)
	}
	m.mu.Unlock()
	if wake != nil {
		wake <- struct{}{}
	}
}

func goRTMutexTryLock(h uintptr) bool {
	return goLookupKind(h, goKindMutex).data.(*goMutex).locked.CompareAndSwap(false, true)
}

func goRTMutexUnlock(h uintptr) {
	m := goLookupKind(h, goKindMutex).data.(*goMutex)
	if !m.locked.CompareAndSwap(true, false) {
		goFatal("go_mutex_unlock: unlock of unlocked mutex")
	}
	if m.waiting.Load() > 0 {
		m.wakeOne()
	}
}

func goRTMutexFree(h uintptr) { goFree(h, goKindMutex) }

// goOnce runs one initializer: begin hands the right to the first caller and
// makes the others wait for end.
type goOnce struct {
	state atomic.Int32 // 0 not started, 1 running, 2 done; changed under mu
	mu    sync.Mutex
	done  chan struct{}
}

func goRTOnceMake(program uintptr) uintptr {
	return goNewObject(program, &goObject{kind: goKindOnce, data: &goOnce{done: make(chan struct{})}})
}

// goRTOnceBegin is go_once_begin: 1 for the one caller that must run the
// initializer and then call go_once_end; 0 once the initializer has finished
// (the caller waited for it if it was running); -1 if the program is closing
// while it waited.
func goRTOnceBegin(h uintptr) int32 {
	o := goLookupKind(h, goKindOnce)
	n := o.data.(*goOnce)
	if n.state.Load() == 2 {
		return 0
	}
	n.mu.Lock()
	switch n.state.Load() {
	case 0:
		n.state.Store(1)
		n.mu.Unlock()
		return 1
	case 2:
		n.mu.Unlock()
		return 0
	}
	n.mu.Unlock()
	select {
	case <-n.done:
		return 0
	case <-o.rt.quit:
		return -1
	}
}

func goRTOnceEnd(h uintptr) {
	n := goLookupKind(h, goKindOnce).data.(*goOnce)
	n.mu.Lock()
	if n.state.Load() != 1 {
		n.mu.Unlock()
		goFatal("go_once_end: no initializer is running (go_once_begin did not return 1, or go_once_end was already called)")
	}
	n.state.Store(2)
	n.mu.Unlock()
	close(n.done)
}

func goRTOnceFree(h uintptr) { goFree(h, goKindOnce) }
