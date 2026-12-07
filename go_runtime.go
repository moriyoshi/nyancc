package nyancc

// The Go side of <nyancc/go.h> (docs/GOROUTINES.md, docs/PLAN-goroutines.md).
// The header's operations are extern "Go" prototypes. CompileProgramWithSymbols
// adds the functions below to NativeSymbols.GoFunctions, so the embedder
// supplies nothing, and gives every program that uses one a goProgramRuntime:
// its identity (a word that the header's __nyancc_go_program object holds), its
// quit channel (Program.Close closes it, so that blocked operations return
// false and the goroutines can finish) and the registry of its entries.
//
// Channels live in one process-wide handle table. A handle is
// generation<<indexBits | index; a lookup compares the whole handle with the
// one the channel was made with, so a freed, reused or invented handle is a
// fatal error with a message, never a wrong channel. The table is lock-free
// for operations (atomic loads) and takes a mutex to make and free.

import (
	"fmt"
	"math/bits"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// goProgramSymbol is the object of <nyancc/go.h> that holds the program's
// identity.
const goProgramSymbol = "__nyancc_go_program"

// goRuntimeFunctions are the call-outs of <nyancc/go.h>, by the C name.
var goRuntimeFunctions = map[string]any{
	"__nyancc_go_chan_make": goRTChanMake,
	"__nyancc_go_spawn":     goRTSpawn,
	"__nyancc_go_shutdown":  goRTShutdown,
	"go_chan_send":          goRTChanSend,
	"go_chan_recv":          goRTChanRecv,
	"go_chan_try_send":      goRTChanTrySend,
	"go_chan_try_recv":      goRTChanTryRecv,
	"go_chan_close":         goRTChanClose,
	"go_chan_len":           goRTChanLen,
	"go_chan_cap":           goRTChanCap,
	"go_chan_free":          goRTChanFree,

	// go_runtime_sync.go
	"__nyancc_go_select":     goRTSelect,
	"__nyancc_go_sleep_ns":   goRTSleepNS,
	"__nyancc_go_after":      goRTAfter,
	"__nyancc_go_tick":       goRTTick,
	"__nyancc_go_wg_make":    goRTWGMake,
	"__nyancc_go_mutex_make": goRTMutexMake,
	"__nyancc_go_once_make":  goRTOnceMake,
	"go_now_ns":              goRTNowNS,
	"go_yield":               goRTYield,
	"go_timer_stop":          goRTTimerStop,
	"go_wg_add":              goRTWGAdd,
	"go_wg_done":             goRTWGDone,
	"go_wg_wait":             goRTWGWait,
	"go_wg_free":             goRTWGFree,
	"go_mutex_lock":          goRTMutexLock,
	"go_mutex_trylock":       goRTMutexTryLock,
	"go_mutex_unlock":        goRTMutexUnlock,
	"go_mutex_free":          goRTMutexFree,
	"go_once_begin":          goRTOnceBegin,
	"go_once_end":            goRTOnceEnd,
	"go_once_free":           goRTOnceFree,
}

// withGoRuntimeSymbols returns symbols with the runtime's call-outs added. A
// name that the embedder supplies itself is refused: the header owns it.
func withGoRuntimeSymbols(symbols NativeSymbols) (NativeSymbols, error) {
	for name := range symbols.GoFunctions {
		if _, reserved := goRuntimeFunctions[name]; reserved {
			return symbols, fmt.Errorf("NativeSymbols.GoFunctions[%q] is reserved for <nyancc/go.h>", name)
		}
	}
	merged := make(map[string]any, len(symbols.GoFunctions)+len(goRuntimeFunctions))
	for name, fn := range symbols.GoFunctions {
		merged[name] = fn
	}
	for name, fn := range goRuntimeFunctions {
		merged[name] = fn
	}
	symbols.GoFunctions = merged
	return symbols, nil
}

// rejectGoRuntimeUnits refuses <nyancc/go.h> in the outputs that carry no Go
// runtime: its operations are calls into the running process's Go runtime.
func rejectGoRuntimeUnits(units []*frontend.IntTranslationUnit, mode string) error {
	for _, unit := range units {
		for _, decl := range unit.Declarations {
			if !decl.GoEntry {
				continue
			}
			if _, reserved := goRuntimeFunctions[decl.Name]; !reserved {
				continue
			}
			output := mode
			switch mode {
			case "object":
				output = "an ELF object (-o, -emit-object)"
			case "syso":
				output = "a .syso package (-emit-syso)"
			case "go-asm":
				output = "Go assembly (-emit-go-asm)"
			}
			return decl.Pos.Errorf("<nyancc/go.h> is available only in JIT programs (CompileProgram, nyancc run): its goroutines and channels are Go runtime objects, which %s does not carry; use <threads.h> there", output)
		}
	}
	return nil
}

// goHandleBits is the width of the index field of a channel handle: the rest
// of the word is the generation.
var goIndexBits = func() uint {
	if unsafe.Sizeof(uintptr(0)) == 4 {
		return 20
	}
	return 32
}()

const (
	goChunkShift = 10
	goChunkSize  = 1 << goChunkShift
)

// goMaxChannels is the number of channels that can be live at once.
var goMaxChannels = func() uintptr {
	if unsafe.Sizeof(uintptr(0)) == 4 {
		return 1 << 20
	}
	return 1 << 26
}()

type goSlot struct {
	ch  atomic.Pointer[goObject]
	gen uintptr // the generation of the next channel in the slot; guarded by goTable.mu
}

type goChunk [goChunkSize]goSlot

var goTable struct {
	mu     sync.Mutex
	next   uintptr // slots handed out so far
	free   []uintptr
	chunks [1 << 16]atomic.Pointer[goChunk]
}

// goKind says what a handle of the table names.
type goKind uint8

const (
	goKindChan goKind = iota
	goKindWaitGroup
	goKindMutex
	goKindOnce
)

func (k goKind) String() string {
	switch k {
	case goKindChan:
		return "channel"
	case goKindWaitGroup:
		return "wait group"
	case goKindMutex:
		return "mutex"
	}
	return "once"
}

// goObject is one entry of the handle table: a channel, a wait group, a mutex
// or a once (go_runtime_sync.go). A channel of an element size with a Go
// type of its own (0, 1, 2, 4, 8, 16, 24 and 32 bytes) is a typed Go channel
// in ch and needs no reflection; any other size takes the slow path.
type goObject struct {
	// The fields of every operation first, to share a cache line.
	handle     uintptr
	rt         *goProgramRuntime
	ch         any // chan struct{}, chan uint8 ... chan [32]byte; nil for the other sizes
	size       int
	kind       goKind
	cap        int
	slow       *goSlowChan // the channel of an element size without a typed channel
	timer      *goTimer    // the timer behind go_after and go_tick, else nil
	data       any         // *goWaitGroup, *goMutex or *goOnce
	prev, next *goObject   // the program's objects; guarded by goTable.mu
}

// goSlowChan is a channel of [size]byte made with reflect (an element size
// without a typed channel). go_host.go views the same channel as a Go chan
// of the host's element type, so the channel must stay a chan [size]byte.
type goSlowChan struct {
	vt reflect.Type // [size]byte
	cv reflect.Value
}

// value is the channel as a reflect value (the blocking go_select).
func (c *goObject) value() reflect.Value {
	if c.slow != nil {
		return c.slow.cv
	}
	return reflect.ValueOf(c.ch)
}

// elemType is the element type of the channel.
func (c *goObject) elemType() reflect.Type {
	if c.slow != nil {
		return c.slow.vt
	}
	return reflect.TypeOf(c.ch).Elem()
}

// view is the element at p as a reflect value of the channel's array type.
func (c *goObject) view(p uintptr) reflect.Value { return reflect.NewAt(c.slow.vt, goPtr(p)).Elem() }

func goFatal(format string, args ...any) {
	panic("nyancc: <nyancc/go.h>: " + fmt.Sprintf(format, args...))
}

func goPtr(p uintptr) unsafe.Pointer { return unsafe.Add(nil, p) }

// goProgramRuntime is the state of one Program that uses <nyancc/go.h>.
type goProgramRuntime struct {
	id        uintptr
	cell      *uintptr
	quit      chan struct{}
	closing   atomic.Bool   // set before quit is closed: a cheap go_shutdown
	quitValue reflect.Value // quit, for reflect.Select
	quitOnce  sync.Once
	program   *Program

	// head is the first of the program's objects, a list through
	// goObject.next (goTable.mu): every live object, for release.
	head *goObject

	// entries maps the address of a name in the program's data to its entry.
	// It is replaced whole when an entry is added, so reads take no lock.
	entries   atomic.Pointer[map[uintptr]*goEntry]
	lastEntry atomic.Pointer[goEntry] // the entry of the last GO: a loop that starts one function skips the map
	entriesMu sync.Mutex

	// pool is the idle goroutines that run GO: a goroutine whose stack has
	// grown for a program's function is kept for the next GO.
	//
	// The pool is lock-free: its members hold one of goMaxIdleWorkers slots
	// (held is the slots in use, slots the workers in them), and a member
	// that waits for a job has its bit set in idle. GO takes a waiting member
	// by clearing its bit; a worker that finds no free slot ends.
	held     atomic.Uint64
	idle     atomic.Uint64
	slots    [goMaxIdleWorkers]atomic.Pointer[goWorker]
	poolDone atomic.Bool
	workers  sync.WaitGroup
}

type goEntry struct {
	key    uintptr // the address of the name in the program's data
	name   string
	params int
	code   *execution.Code // the entry's code, nil when Program.Call must find it
}

var goPrograms struct {
	mu   sync.Mutex
	next uintptr
	m    sync.Map // id -> *goProgramRuntime
	last atomic.Pointer[goProgramRuntime]
}

func newGoProgramRuntime() *goProgramRuntime {
	goPrograms.mu.Lock()
	goPrograms.next++
	id := goPrograms.next
	goPrograms.mu.Unlock()
	rt := &goProgramRuntime{id: id, cell: new(uintptr), quit: make(chan struct{})}
	rt.quitValue = reflect.ValueOf(rt.quit)
	*rt.cell = id
	goPrograms.m.Store(id, rt)
	return rt
}

// address is where the header's __nyancc_go_program lives.
func (rt *goProgramRuntime) address() uintptr { return uintptr(unsafe.Pointer(rt.cell)) }

// shutdown makes every blocked operation of the program return false. Close
// calls it before it waits for the goroutines.
func (rt *goProgramRuntime) shutdown() {
	rt.quitOnce.Do(func() {
		rt.closing.Store(true)
		close(rt.quit)
		rt.poolDone.Store(true)
		// Every waiting member, and every one that starts to wait after
		// this, ends (work checks poolDone after it sets its bit).
		for m := rt.idle.Swap(0); m != 0; m &= m - 1 {
			close(rt.slots[bits.TrailingZeros64(m)].Load().wake)
		}
	})
}

// release frees the program's channels and its identity: after Close, or
// when the compile failed.
func (rt *goProgramRuntime) release() error {
	rt.shutdown()
	goTable.mu.Lock()
	objects := make([]*goObject, 0, 16)
	for o := rt.head; o != nil; o = o.next {
		objects = append(objects, o)
	}
	goTable.mu.Unlock()
	for _, o := range objects {
		o.stopTimer()
		goTableRemove(o)
	}
	goPrograms.m.Delete(rt.id)
	goPrograms.last.CompareAndSwap(rt, nil)
	rt.workers.Wait()
	return nil
}

func goProgramOf(id uintptr) *goProgramRuntime {
	if rt := goPrograms.last.Load(); rt != nil && rt.id == id {
		return rt
	}
	v, ok := goPrograms.m.Load(id)
	if !ok {
		goFatal("unknown program %d (the program was closed, or the call does not come from a program that includes <nyancc/go.h>)", id)
	}
	rt := v.(*goProgramRuntime)
	goPrograms.last.Store(rt)
	return rt
}

// goTableAdd gives c its handle and links it into its program's list: one
// critical section for both.
func goTableAdd(c *goObject) uintptr {
	goTable.mu.Lock()
	defer goTable.mu.Unlock()
	var index uintptr
	if n := len(goTable.free); n > 0 {
		index = goTable.free[n-1]
		goTable.free = goTable.free[:n-1]
	} else {
		if goTable.next >= goMaxChannels {
			goFatal("more than %d channels are live; free the ones that are done with go_chan_free", goMaxChannels)
		}
		index = goTable.next
		goTable.next++
	}
	chunk := goTable.chunks[index>>goChunkShift].Load()
	if chunk == nil {
		chunk = new(goChunk)
		goTable.chunks[index>>goChunkShift].Store(chunk)
	}
	slot := &chunk[index&(goChunkSize-1)]
	genMask := (uintptr(1) << (8*uint(unsafe.Sizeof(uintptr(0))) - goIndexBits)) - 1
	slot.gen = (slot.gen + 1) & genMask
	if slot.gen == 0 {
		slot.gen = 1
	}
	c.handle = slot.gen<<goIndexBits | index
	slot.ch.Store(c)
	if rt := c.rt; rt != nil {
		c.next = rt.head
		if rt.head != nil {
			rt.head.prev = c
		}
		rt.head = c
	}
	return c.handle
}

// goTableRemove frees the slot of c and unlinks it from its program; it does
// nothing if c is already gone.
func goTableRemove(c *goObject) {
	goTable.mu.Lock()
	defer goTable.mu.Unlock()
	h := c.handle
	index := h & (uintptr(1)<<goIndexBits - 1)
	chunk := goTable.chunks[index>>goChunkShift].Load()
	if chunk == nil {
		return
	}
	slot := &chunk[index&(goChunkSize-1)]
	if slot.ch.Load() != c {
		return
	}
	slot.ch.Store(nil)
	goTable.free = append(goTable.free, index)
	if c.prev != nil {
		c.prev.next = c.next
	} else if c.rt != nil {
		c.rt.head = c.next
	}
	if c.next != nil {
		c.next.prev = c.prev
	}
	c.prev, c.next = nil, nil
}

func goLookup(h uintptr) *goObject {
	c := goLookupAny(h)
	if c.kind != goKindChan {
		goFatal("handle %#x is a %s, not a channel", h, c.kind)
	}
	return c
}

// goLookupKind finds the object of a handle that must be of the given kind.
func goLookupKind(h uintptr, kind goKind) *goObject {
	c := goLookupAny(h)
	if c.kind != kind {
		goFatal("handle %#x is a %s, not a %s", h, c.kind, kind)
	}
	return c
}

func goLookupAny(h uintptr) *goObject {
	index := h & (uintptr(1)<<goIndexBits - 1)
	if index < goMaxChannels {
		if chunk := goTable.chunks[index>>goChunkShift].Load(); chunk != nil {
			if c := chunk[index&(goChunkSize-1)].ch.Load(); c != nil && c.handle == h {
				return c
			}
		}
	}
	goFatal("invalid channel handle %#x: not made by go_chan_make, already freed with go_chan_free, or its program has been closed", h)
	return nil
}

func goRTChanMake(program, size, capacity uintptr) uintptr {
	rt := goProgramOf(program)
	if size >= 1<<16 {
		goFatal("go_chan_make: element size %d bytes exceeds the 65,535 bytes of a Go channel element", size)
	}
	if capacity >= 1<<30 {
		goFatal("go_chan_make: capacity %d is too large", capacity)
	}
	c := &goObject{rt: rt, size: int(size), cap: int(capacity)}
	switch size {
	case 0:
		c.ch = make(chan struct{}, capacity)
	case 1:
		c.ch = make(chan uint8, capacity)
	case 2:
		c.ch = make(chan uint16, capacity)
	case 4:
		c.ch = make(chan uint32, capacity)
	case 8:
		c.ch = make(chan uint64, capacity)
	case 16:
		c.ch = make(chan [16]byte, capacity)
	case 24:
		c.ch = make(chan [24]byte, capacity)
	case 32:
		c.ch = make(chan [32]byte, capacity)
	default:
		vt := reflect.ArrayOf(int(size), reflect.TypeFor[uint8]())
		c.slow = &goSlowChan{vt: vt, cv: reflect.MakeChan(reflect.ChanOf(reflect.BothDir, vt), int(capacity))}
	}
	return goTableAdd(c)
}

func goRTChanFree(h uintptr) {
	c := goLookup(h)
	c.stopTimer()
	goTableRemove(c)
}

func goRTChanClose(h uintptr) {
	c := goLookup(h)
	switch c.size {
	case 0:
		close(c.ch.(chan struct{}))
	case 1:
		close(c.ch.(chan uint8))
	case 2:
		close(c.ch.(chan uint16))
	case 4:
		close(c.ch.(chan uint32))
	case 8:
		close(c.ch.(chan uint64))
	case 16:
		close(c.ch.(chan [16]byte))
	case 24:
		close(c.ch.(chan [24]byte))
	case 32:
		close(c.ch.(chan [32]byte))
	default:
		c.slow.cv.Close()
	}
}

func goRTChanLen(h uintptr) uintptr {
	c := goLookup(h)
	switch c.size {
	case 0:
		return uintptr(len(c.ch.(chan struct{})))
	case 1:
		return uintptr(len(c.ch.(chan uint8)))
	case 2:
		return uintptr(len(c.ch.(chan uint16)))
	case 4:
		return uintptr(len(c.ch.(chan uint32)))
	case 8:
		return uintptr(len(c.ch.(chan uint64)))
	case 16:
		return uintptr(len(c.ch.(chan [16]byte)))
	case 24:
		return uintptr(len(c.ch.(chan [24]byte)))
	case 32:
		return uintptr(len(c.ch.(chan [32]byte)))
	}
	return uintptr(c.slow.cv.Len())
}

func goRTChanCap(h uintptr) uintptr { return uintptr(goLookup(h).cap) }

func goRTShutdown(program uintptr) bool { return goProgramOf(program).closing.Load() }

// Sending and receiving first try without blocking, which is all that a
// channel with room (or elements) or a waiting partner needs; only then they
// wait, together with the program's quit channel.

func goSend[T any](ch chan T, p uintptr, quit <-chan struct{}) bool {
	v := *(*T)(goPtr(p))
	select {
	case ch <- v:
		return true
	default:
	}
	select {
	case ch <- v:
		return true
	case <-quit:
		return false
	}
}

func goRecv[T any](ch chan T, p uintptr, quit <-chan struct{}) bool {
	select {
	case v, ok := <-ch:
		if ok {
			*(*T)(goPtr(p)) = v
		}
		return ok
	default:
	}
	select {
	case v, ok := <-ch:
		if ok {
			*(*T)(goPtr(p)) = v
		}
		return ok
	case <-quit:
		return false
	}
}

func goTrySend[T any](ch chan T, p uintptr) bool {
	select {
	case ch <- *(*T)(goPtr(p)):
		return true
	default:
		return false
	}
}

func goTryRecv[T any](ch chan T, p uintptr) int32 {
	select {
	case v, ok := <-ch:
		if !ok {
			return -1
		}
		*(*T)(goPtr(p)) = v
		return 1
	default:
		return 0
	}
}

func goRTChanSend(h, p uintptr) bool {
	c := goLookup(h)
	quit := c.rt.quit
	switch c.size {
	case 0:
		return goSend(c.ch.(chan struct{}), p, quit)
	case 1:
		return goSend(c.ch.(chan uint8), p, quit)
	case 2:
		return goSend(c.ch.(chan uint16), p, quit)
	case 4:
		return goSend(c.ch.(chan uint32), p, quit)
	case 8:
		return goSend(c.ch.(chan uint64), p, quit)
	case 16:
		return goSend(c.ch.(chan [16]byte), p, quit)
	case 24:
		return goSend(c.ch.(chan [24]byte), p, quit)
	case 32:
		return goSend(c.ch.(chan [32]byte), p, quit)
	}
	cv := c.slow.cv
	v := c.view(p)
	if cv.TrySend(v) {
		return true
	}
	chosen, _, _ := reflect.Select([]reflect.SelectCase{
		{Dir: reflect.SelectSend, Chan: cv, Send: v},
		{Dir: reflect.SelectRecv, Chan: c.rt.quitValue},
	})
	return chosen == 0
}

func goRTChanRecv(h, p uintptr) bool {
	c := goLookup(h)
	quit := c.rt.quit
	switch c.size {
	case 0:
		return goRecv(c.ch.(chan struct{}), p, quit)
	case 1:
		return goRecv(c.ch.(chan uint8), p, quit)
	case 2:
		return goRecv(c.ch.(chan uint16), p, quit)
	case 4:
		return goRecv(c.ch.(chan uint32), p, quit)
	case 8:
		return goRecv(c.ch.(chan uint64), p, quit)
	case 16:
		return goRecv(c.ch.(chan [16]byte), p, quit)
	case 24:
		return goRecv(c.ch.(chan [24]byte), p, quit)
	case 32:
		return goRecv(c.ch.(chan [32]byte), p, quit)
	}
	cv := c.slow.cv
	if v, ok := cv.TryRecv(); v.IsValid() {
		if ok {
			c.view(p).Set(v)
		}
		return ok
	}
	chosen, v, ok := reflect.Select([]reflect.SelectCase{
		{Dir: reflect.SelectRecv, Chan: cv},
		{Dir: reflect.SelectRecv, Chan: c.rt.quitValue},
	})
	if chosen != 0 || !ok {
		return false
	}
	c.view(p).Set(v)
	return true
}

// trySend is go_chan_try_send on an object that is known to be a channel.
func (c *goObject) trySend(p uintptr) bool {
	switch c.size {
	case 0:
		return goTrySend(c.ch.(chan struct{}), p)
	case 1:
		return goTrySend(c.ch.(chan uint8), p)
	case 2:
		return goTrySend(c.ch.(chan uint16), p)
	case 4:
		return goTrySend(c.ch.(chan uint32), p)
	case 8:
		return goTrySend(c.ch.(chan uint64), p)
	case 16:
		return goTrySend(c.ch.(chan [16]byte), p)
	case 24:
		return goTrySend(c.ch.(chan [24]byte), p)
	case 32:
		return goTrySend(c.ch.(chan [32]byte), p)
	}
	return c.slow.cv.TrySend(c.view(p))
}

// tryRecv is go_chan_try_recv: 1 received, 0 nothing ready, -1 closed.
func (c *goObject) tryRecv(p uintptr) int32 {
	switch c.size {
	case 0:
		return goTryRecv(c.ch.(chan struct{}), p)
	case 1:
		return goTryRecv(c.ch.(chan uint8), p)
	case 2:
		return goTryRecv(c.ch.(chan uint16), p)
	case 4:
		return goTryRecv(c.ch.(chan uint32), p)
	case 8:
		return goTryRecv(c.ch.(chan uint64), p)
	case 16:
		return goTryRecv(c.ch.(chan [16]byte), p)
	case 24:
		return goTryRecv(c.ch.(chan [24]byte), p)
	case 32:
		return goTryRecv(c.ch.(chan [32]byte), p)
	}
	v, ok := c.slow.cv.TryRecv()
	if !v.IsValid() {
		return 0
	}
	if !ok {
		return -1
	}
	c.view(p).Set(v)
	return 1
}

func goRTChanTrySend(h, p uintptr) bool  { return goLookup(h).trySend(p) }
func goRTChanTryRecv(h, p uintptr) int32 { return goLookup(h).tryRecv(p) }

// entry resolves the name that GO(f, ...) passes (a string literal of the
// program) to a go_abi function of the program, once per literal.
func (rt *goProgramRuntime) entry(namePtr uintptr) *goEntry {
	if m := rt.entries.Load(); m != nil {
		if e := (*m)[namePtr]; e != nil {
			return e
		}
	}
	var name strings.Builder
	for i := uintptr(0); ; i++ {
		b := *(*byte)(goPtr(namePtr + i))
		if b == 0 {
			break
		}
		if i >= 255 {
			goFatal("GO: the function name is not a string literal")
		}
		name.WriteByte(b)
	}
	p := rt.program
	symbol, ok := p.exports[name.String()]
	if !ok {
		goFatal("GO(%s, ...): the program has no function %q with external linkage (a function that GO starts must not be static)", name.String(), name.String())
	}
	if !strings.HasPrefix(symbol, "go:") {
		goFatal("GO(%s, ...): %q is not a [[nyancc::go_abi]] function; a goroutine runs a go_abi function", name.String(), name.String())
	}
	signature := p.goSignatures[name.String()]
	if signature == nil {
		goFatal("GO(%s, ...): %q has no Go entry", name.String(), name.String())
	}
	if len(signature.Params) > 4 {
		goFatal("GO(%s, ...): %q takes %d parameters; GO passes at most 4", name.String(), name.String(), len(signature.Params))
	}
	for i, param := range signature.Params {
		if param.Typ.IsFloating() || param.Typ.IsMemoryValue() {
			goFatal("GO(%s, ...): parameter %d of %q has type %s; GO passes integers and pointers only", name.String(), i+1, name.String(), param.Typ.Name)
		}
	}
	e := &goEntry{key: namePtr, name: name.String(), params: len(signature.Params)}
	// GO runs inside a call of the program, which holds p.mu for reading, so
	// p.native is there. A captured entry is called by Program.Call.
	if _, captured := p.captures[e.name]; !captured && p.native != nil {
		e.code = p.native.codes[symbol]
	}
	rt.entriesMu.Lock()
	next := make(map[uintptr]*goEntry)
	if m := rt.entries.Load(); m != nil {
		for k, v := range *m {
			next[k] = v
		}
	}
	next[namePtr] = e
	rt.entries.Store(&next)
	rt.entriesMu.Unlock()
	return e
}

// goStackHint is the stack, in bytes, that a goroutine of GO is given before
// it enters the program: the generated code grows the stack call by call
// otherwise, each time with more frames to copy.
const goStackHint = 2048

var goStackSink byte

// goGrowStack makes the goroutine's stack at least goStackHint bytes in one
// step, at a depth where copying it is cheap.
//
//go:noinline
func goGrowStack() {
	var buf [goStackHint]byte
	goTouch(&buf)
}

//go:noinline
func goTouch(p *[goStackHint]byte) { goStackSink = p[len(p)-1] }

// goWorker is a goroutine that runs the jobs of GO one after the other. The
// job (the entry and its arguments) is in the worker itself, so that a GO
// moves no copy through a channel and the argument slice that the call takes
// is not a fresh allocation.
type goWorker struct {
	rt   *goProgramRuntime
	e    *goEntry
	args [4]uintptr
	wake chan struct{} // made when the worker first goes idle
	slot int8          // the worker's slot of the pool, -1 before it has one
}

// goMaxIdleWorkers bounds the goroutines that a program keeps waiting for the
// next GO. It is the width of the pool's masks.
const goMaxIdleWorkers = 64

// run runs the worker's job like Program.Call does, with the lookups done once.
func (rt *goProgramRuntime) run(w *goWorker) {
	p := rt.program
	e := w.e
	if e.code == nil {
		// A closed program (ErrClosed) means the goroutine never started.
		p.Call(e.name, w.args[:e.params]...)
		return
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.native == nil || p.closed {
		return
	}
	e.code.Call(w.args[:e.params]...)
	runtime.KeepAlive(p.native)
}

// claimSlot gives the worker a slot of the pool, or reports that all are in
// use.
func (rt *goProgramRuntime) claimSlot(w *goWorker) bool {
	for {
		h := rt.held.Load()
		if h == ^uint64(0) {
			return false
		}
		i := bits.TrailingZeros64(^h)
		if rt.held.CompareAndSwap(h, h|1<<i) {
			w.slot = int8(i)
			rt.slots[i].Store(w)
			return true
		}
	}
}

// work is the goroutine of a worker: it runs its job, then waits for the next
// one for as long as the pool has room and the program is open.
func (w *goWorker) work() {
	rt := w.rt
	defer rt.workers.Done()
	goGrowStack()
	for {
		rt.run(w)
		if w.slot < 0 {
			if rt.poolDone.Load() || !rt.claimSlot(w) {
				return
			}
			w.wake = make(chan struct{}, 1)
		}
		bit := uint64(1) << w.slot
		rt.idle.Or(bit)
		if rt.poolDone.Load() && rt.idle.And(^bit)&bit != 0 {
			return // the program is closing, and nobody has taken the worker
		}
		if _, ok := <-w.wake; !ok {
			return // the program is closing
		}
	}
}

func goRTSpawn(program, namePtr, nargs, a0, a1, a2, a3 uintptr) {
	rt := goProgramOf(program)
	if rt.closing.Load() {
		return
	}
	e := rt.lastEntry.Load()
	if e == nil || e.key != namePtr {
		e = rt.entry(namePtr)
		rt.lastEntry.Store(e)
	}
	if int(nargs) != e.params {
		goFatal("GO(%s, ...): %d arguments for %d parameters", e.name, nargs, e.params)
	}
	for m := rt.idle.Load(); m != 0; m = rt.idle.Load() {
		bit := uint64(1) << bits.TrailingZeros64(m)
		if rt.idle.And(^bit)&bit == 0 {
			continue // another GO took it
		}
		w := rt.slots[bits.TrailingZeros64(bit)].Load()
		w.e, w.args = e, [4]uintptr{a0, a1, a2, a3}
		w.wake <- struct{}{} // room: one job at a time, and the worker has taken the last
		return
	}
	rt.workers.Add(1)
	go (&goWorker{rt: rt, e: e, args: [4]uintptr{a0, a1, a2, a3}, slot: -1}).work()
}
