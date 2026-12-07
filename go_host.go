package nyancc

// The host side of <nyancc/go.h> (docs/GOROUTINES.md, "Host API"): Go code
// makes channels, wait groups and mutexes that C code of a Program uses by
// handle, and gets typed Go views of the ones that C made.
//
// A channel of the handle table is one Go channel whose element type is
// chosen by the element size alone (go_runtime.go: uint8 ... uint64,
// [16]byte, [24]byte, [32]byte, else [size]byte). A Go program wants its own
// element type, so Chan[T] does not copy through an adapter: it views the same
// runtime channel (the same hchan, hence the same buffer, queues and close
// state) as a chan T. That is sound for the types that are admitted, which
// are pointer-free: the runtime moves elemsize bytes with the channel's own
// element type and never looks at the static type of the view, and the
// collector has nothing to scan in the buffer. A channel made by the host
// (MakeChan, RegisterChan) keeps its own element type underneath; the table
// views it as the canonical channel of its size, in the other direction.

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"unsafe"

	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/nyanjit/nyancc/internal/frontend"
)

var (
	// ErrInvalidHandle is wrapped by the errors of the host accessors for a
	// handle that names no live object of the program in the requested kind
	// and element size: freed, never made, of another program, a channel
	// where a mutex was asked for, an element size that differs.
	ErrInvalidHandle = errors.New("nyancc: invalid <nyancc/go.h> handle")
	// ErrChanClosed is returned by Chan[T] for a send on, or a second close
	// of, a closed channel (Go would panic).
	ErrChanClosed = errors.New("nyancc: channel is closed")
)

const goFatalPrefix = "nyancc: <nyancc/go.h>: "

// hostGuard runs f and turns a fatal message of the runtime (goFatal: a panic
// with a string that starts with goFatalPrefix) into an error. Other panics
// pass through.
func hostGuard(f func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			s, ok := r.(string)
			if !ok || !strings.HasPrefix(s, goFatalPrefix) {
				panic(r)
			}
			err = errors.New(s)
		}
	}()
	f()
	return nil
}

// hostRuntime is the runtime of a program that can make handles.
func (p *Program) hostRuntime() (*goProgramRuntime, error) {
	if p == nil {
		return nil, execution.ErrClosed
	}
	rt := p.goRT
	if rt == nil {
		return nil, errors.New("nyancc: the program does not include <nyancc/go.h>, so it has no channels")
	}
	if rt.closing.Load() {
		return nil, execution.ErrClosed
	}
	return rt, nil
}

// hostLookup finds the live object of a handle of the program, of a kind.
func hostLookup(rt *goProgramRuntime, h uintptr, kind goKind) (o *goObject, err error) {
	err = hostGuard(func() { o = goLookupAny(h) })
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalidHandle, strings.TrimPrefix(err.Error(), goFatalPrefix))
	}
	if o.rt != rt {
		return nil, fmt.Errorf("%w: handle %#x belongs to another program", ErrInvalidHandle, h)
	}
	if o.kind != kind {
		return nil, fmt.Errorf("%w: handle %#x is a %s, not a %s", ErrInvalidHandle, h, o.kind, kind)
	}
	return o, nil
}

// hostAdded reports an error if the program is closing after an object was
// made: Close frees what it finds, and an object that slipped in after that
// would stay in the table.
func hostAdded(rt *goProgramRuntime, h uintptr) error {
	if rt.closing.Load() {
		hostFree(h)
		return execution.ErrClosed
	}
	return nil
}

func hostFree(h uintptr) error {
	return hostGuard(func() {
		o := goLookupAny(h)
		o.stopTimer()
		goTableRemove(o)
	})
}

// goUnitsUseRuntime reports whether a unit declares an operation of
// <nyancc/go.h> (the header's prototypes are in every unit that includes it).
func goUnitsUseRuntime(units []*frontend.IntTranslationUnit) bool {
	for _, unit := range units {
		for _, decl := range unit.Declarations {
			if !decl.GoEntry {
				continue
			}
			if _, reserved := goRuntimeFunctions[decl.Name]; reserved {
				return true
			}
		}
	}
	return false
}

// Closing returns a channel that is closed when Close begins, for host code
// that waits on a channel from Chan.Chan with select. It is nil (it never
// becomes ready) for a program that does not include <nyancc/go.h>.
func (p *Program) Closing() <-chan struct{} {
	if p == nil || p.goRT == nil {
		return nil
	}
	return p.goRT.quit
}

// checkChanElem says whether T can be the element of a channel that C code
// shares: no pointer of any kind (Go pointers must not cross, and C cannot
// make one), at most 65,535 bytes.
func checkChanElem(t reflect.Type) error {
	if t.Size() >= 1<<16 {
		return fmt.Errorf("nyancc: element type %s is %d bytes; a shared channel takes less than 65,536", t, t.Size())
	}
	if why := pointerKind(t); why != "" {
		return fmt.Errorf("nyancc: element type %s contains %s; only pointer-free types (numbers, bools, arrays and structs of them) can cross to C", t, why)
	}
	return nil
}

// pointerKind names what makes t unfit, or "".
func pointerKind(t reflect.Type) string {
	switch t.Kind() {
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128:
		return ""
	case reflect.Array:
		return pointerKind(t.Elem())
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			if why := pointerKind(t.Field(i).Type); why != "" {
				return why
			}
		}
		return ""
	}
	return "a " + t.Kind().String() + " (" + t.String() + ")"
}

// chanPointer is the runtime channel behind ch.
func chanPointer[T any](ch chan T) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&ch)) }

// chanView views the runtime channel at hp as a chan T.
func chanView[T any](hp unsafe.Pointer) chan T {
	var ch chan T
	*(*unsafe.Pointer)(unsafe.Pointer(&ch)) = hp
	return ch
}

// hostCanonical makes the table object of the runtime channel hp, viewed as
// the channel type that go_runtime.go uses for the element size.
func hostCanonical(rt *goProgramRuntime, hp unsafe.Pointer, size, capacity int) *goObject {
	c := &goObject{rt: rt, size: size, cap: capacity}
	switch size {
	case 0:
		c.ch = chanView[struct{}](hp)
	case 1:
		c.ch = chanView[uint8](hp)
	case 2:
		c.ch = chanView[uint16](hp)
	case 4:
		c.ch = chanView[uint32](hp)
	case 8:
		c.ch = chanView[uint64](hp)
	case 16:
		c.ch = chanView[[16]byte](hp)
	case 24:
		c.ch = chanView[[24]byte](hp)
	case 32:
		c.ch = chanView[[32]byte](hp)
	default:
		vt := reflect.ArrayOf(size, reflect.TypeFor[uint8]())
		cv := reflect.New(reflect.ChanOf(reflect.BothDir, vt)).Elem()
		*(*unsafe.Pointer)(cv.Addr().UnsafePointer()) = hp
		c.slow = &goSlowChan{vt: vt, cv: cv}
	}
	return c
}

// NewChan makes a channel of elemSize-byte elements (0 to 65,535) and the
// given capacity (0: unbuffered) and returns its handle, the value that C
// code passes as a go_chan. The program must include <nyancc/go.h> (it has a
// runtime), and the channel lives until it is freed (go_chan_free in C,
// Chan.Free) or until Program.Close, as a channel that C made. Use ChanOf to
// send and receive from Go.
func (p *Program) NewChan(elemSize, capacity int) (uintptr, error) {
	rt, err := p.hostRuntime()
	if err != nil {
		return 0, err
	}
	if elemSize < 0 || elemSize >= 1<<16 {
		return 0, fmt.Errorf("nyancc: element size %d is outside 0 to 65,535 bytes", elemSize)
	}
	if capacity < 0 || capacity >= 1<<30 {
		return 0, fmt.Errorf("nyancc: capacity %d is outside 0 to 2^30-1", capacity)
	}
	var h uintptr
	if err := hostGuard(func() { h = goRTChanMake(rt.id, uintptr(elemSize), uintptr(capacity)) }); err != nil {
		return 0, err
	}
	if err := hostAdded(rt, h); err != nil {
		return 0, err
	}
	return h, nil
}

// Chan is a typed Go view of a channel of the handle table: the same Go
// channel that C code sees through its go_chan, so a value sent here is
// received by C and the reverse, and a close is seen on both sides. T must
// be pointer-free (numbers, bools, and arrays and structs of them) and must
// have the element size of the channel.
//
// Who closes: whoever sends last, as in Go. Chan.Close and go_chan_close are
// the same close; the second one is an error here and fatal in C.
type Chan[T any] struct {
	rt     *goProgramRuntime
	handle uintptr
	ch     chan T
}

// MakeChan makes a channel of T with the given capacity in the program's
// handle table (see NewChan).
func MakeChan[T any](p *Program, capacity int) (*Chan[T], error) {
	t := reflect.TypeFor[T]()
	if err := checkChanElem(t); err != nil {
		return nil, err
	}
	if _, err := p.hostRuntime(); err != nil {
		return nil, err
	}
	if capacity < 0 || capacity >= 1<<30 {
		return nil, fmt.Errorf("nyancc: capacity %d is outside 0 to 2^30-1", capacity)
	}
	return RegisterChan(p, make(chan T, capacity))
}

// RegisterChan puts a channel that the host made into the program's handle
// table, so that C code can use it by the handle of the result; the channel
// stays the host's own (a goroutine of the host that ranges over it sees what
// C sends). The channel must be a non-nil bidirectional chan of a pointer-free
// type. Registering one channel twice gives two handles; freeing one leaves
// the other and the channel alone. Registering does not copy the channel's
// buffered elements anywhere: they are shared.
func RegisterChan[T any](p *Program, ch chan T) (*Chan[T], error) {
	t := reflect.TypeFor[T]()
	if err := checkChanElem(t); err != nil {
		return nil, err
	}
	if ch == nil {
		return nil, errors.New("nyancc: RegisterChan of a nil channel")
	}
	rt, err := p.hostRuntime()
	if err != nil {
		return nil, err
	}
	o := hostCanonical(rt, chanPointer(ch), int(t.Size()), cap(ch))
	h := goTableAdd(o)
	if err := hostAdded(rt, h); err != nil {
		return nil, err
	}
	return &Chan[T]{rt: rt, handle: h, ch: ch}, nil
}

// ChanOf views the channel that a handle names (made by C with
// go_chan_make, by NewChan, or registered) as a channel of T. It returns an
// error wrapping ErrInvalidHandle for a freed or invented handle, a handle
// of another program or of another kind, and an element size that differs
// from the size of T, and a plain error for a T that contains pointers.
func ChanOf[T any](p *Program, handle uintptr) (*Chan[T], error) {
	t := reflect.TypeFor[T]()
	if err := checkChanElem(t); err != nil {
		return nil, err
	}
	rt, err := p.hostRuntime()
	if err != nil {
		return nil, err
	}
	o, err := hostLookup(rt, handle, goKindChan)
	if err != nil {
		return nil, err
	}
	if o.size != int(t.Size()) {
		return nil, fmt.Errorf("%w: channel %#x has %d-byte elements, %s has %d", ErrInvalidHandle, handle, o.size, t, t.Size())
	}
	return &Chan[T]{rt: rt, handle: handle, ch: chanView[T](o.value().UnsafePointer())}, nil
}

// Handle is the value that C code uses as the go_chan, for example as an
// argument of Program.Call.
func (c *Chan[T]) Handle() uintptr { return c.handle }

// Chan is the Go channel itself, for select, range and cap. Operations on it
// do not watch the program: a goroutine blocked there is released only by
// the other side or by a close, so select on Program.Closing too.
func (c *Chan[T]) Chan() chan T { return c.ch }

// Len and Cap are the buffered count and the capacity.
func (c *Chan[T]) Len() int { return len(c.ch) }
func (c *Chan[T]) Cap() int { return cap(c.ch) }

// Send blocks until v is sent. It returns ErrChanClosed if the channel is
// closed (before or while it waited) and execution.ErrClosed if the program
// began to close first, as C's go_chan_send returns false then.
func (c *Chan[T]) Send(v T) (err error) {
	defer recoverClosedSend(&err)
	select {
	case c.ch <- v:
		return nil
	default:
	}
	select {
	case c.ch <- v:
		return nil
	case <-c.rt.quit:
		return execution.ErrClosed
	}
}

// TrySend sends without blocking: false if there is no room or no waiting
// receiver. A closed channel is ErrChanClosed.
func (c *Chan[T]) TrySend(v T) (sent bool, err error) {
	defer recoverClosedSend(&err)
	select {
	case c.ch <- v:
		return true, nil
	default:
		return false, nil
	}
}

// Recv blocks until a value arrives. ok is false when the channel is closed
// and drained, or when the program began to close first (Program.Closing
// tells the two apart).
func (c *Chan[T]) Recv() (v T, ok bool) {
	select {
	case v, ok = <-c.ch:
		return v, ok
	default:
	}
	select {
	case v, ok = <-c.ch:
		return v, ok
	case <-c.rt.quit:
		var zero T
		return zero, false
	}
}

// TryRecv receives without blocking, as a select with a default does: ready
// is false when nothing could be received (the channel is open and empty);
// otherwise ok is true for a received value and false for a closed, drained
// channel (v is then the zero value).
func (c *Chan[T]) TryRecv() (v T, ready, ok bool) {
	select {
	case v, ok = <-c.ch:
		return v, true, ok
	default:
		return v, false, false
	}
}

// Close closes the channel: C code that receives sees it as closed and
// drained once the buffer is empty. A second close is ErrChanClosed.
func (c *Chan[T]) Close() (err error) {
	defer func() {
		if r := recover(); r != nil {
			if !isClosedPanic(r) {
				panic(r)
			}
			err = ErrChanClosed
		}
	}()
	close(c.ch)
	return nil
}

// Free removes the handle from the table, as go_chan_free does: C code that
// uses it afterwards is fatal. The channel itself is untouched (still open,
// still usable through Chan()). A handle that is already gone is an error.
func (c *Chan[T]) Free() error {
	if _, err := hostLookup(c.rt, c.handle, goKindChan); err != nil {
		return err
	}
	return hostFree(c.handle)
}

func isClosedPanic(r any) bool {
	e, ok := r.(error)
	if !ok {
		return false
	}
	s := e.Error()
	return strings.Contains(s, "send on closed channel") || strings.Contains(s, "close of closed channel")
}

func recoverClosedSend(err *error) {
	if r := recover(); r != nil {
		if !isClosedPanic(r) {
			panic(r)
		}
		*err = ErrChanClosed
	}
}

// WaitGroup is a Go view of a wait group of the handle table (go_wg in C):
// the same counter, whichever side adds, finishes or waits.
type WaitGroup struct {
	rt     *goProgramRuntime
	handle uintptr
}

// NewWaitGroup makes a wait group with the counter at zero; C code uses
// Handle() as a go_wg. It lives until Free or Program.Close.
func (p *Program) NewWaitGroup() (*WaitGroup, error) {
	rt, err := p.hostRuntime()
	if err != nil {
		return nil, err
	}
	var h uintptr
	if err := hostGuard(func() { h = goRTWGMake(rt.id) }); err != nil {
		return nil, err
	}
	if err := hostAdded(rt, h); err != nil {
		return nil, err
	}
	return &WaitGroup{rt: rt, handle: h}, nil
}

// WaitGroup views the wait group that a handle names (made by go_wg_make or
// NewWaitGroup). A handle of another kind, of another program, or a stale
// one is an error wrapping ErrInvalidHandle.
func (p *Program) WaitGroup(handle uintptr) (*WaitGroup, error) {
	rt, err := p.hostRuntime()
	if err != nil {
		return nil, err
	}
	if _, err := hostLookup(rt, handle, goKindWaitGroup); err != nil {
		return nil, err
	}
	return &WaitGroup{rt: rt, handle: handle}, nil
}

func (w *WaitGroup) Handle() uintptr { return w.handle }

// Add changes the counter by delta. A result below zero is an error and the
// counter stays as it was.
func (w *WaitGroup) Add(delta int) error {
	if _, err := hostLookup(w.rt, w.handle, goKindWaitGroup); err != nil {
		return err
	}
	return hostGuard(func() { goRTWGAdd(w.handle, delta) })
}

// Done is Add(-1).
func (w *WaitGroup) Done() error { return w.Add(-1) }

// Wait blocks until the counter is zero (at once if it is). It returns
// execution.ErrClosed if the program began to close first.
func (w *WaitGroup) Wait() error {
	if _, err := hostLookup(w.rt, w.handle, goKindWaitGroup); err != nil {
		return err
	}
	var ok bool
	if err := hostGuard(func() { ok = goRTWGWait(w.handle) }); err != nil {
		return err
	}
	if !ok {
		return execution.ErrClosed
	}
	return nil
}

// Free removes the wait group from the table (go_wg_free).
func (w *WaitGroup) Free() error {
	if _, err := hostLookup(w.rt, w.handle, goKindWaitGroup); err != nil {
		return err
	}
	return hostFree(w.handle)
}

// Mutex is a Go view of a mutex of the handle table (go_mutex in C). Like
// the C one it is not recursive and has no owner: any goroutine, in Go or in
// C, may unlock.
type Mutex struct {
	rt     *goProgramRuntime
	handle uintptr
}

// NewMutex makes an unlocked mutex; C code uses Handle() as a go_mutex.
func (p *Program) NewMutex() (*Mutex, error) {
	rt, err := p.hostRuntime()
	if err != nil {
		return nil, err
	}
	var h uintptr
	if err := hostGuard(func() { h = goRTMutexMake(rt.id) }); err != nil {
		return nil, err
	}
	if err := hostAdded(rt, h); err != nil {
		return nil, err
	}
	return &Mutex{rt: rt, handle: h}, nil
}

// Mutex views the mutex that a handle names (made by go_mutex_make or
// NewMutex); an error wrapping ErrInvalidHandle otherwise.
func (p *Program) Mutex(handle uintptr) (*Mutex, error) {
	rt, err := p.hostRuntime()
	if err != nil {
		return nil, err
	}
	if _, err := hostLookup(rt, handle, goKindMutex); err != nil {
		return nil, err
	}
	return &Mutex{rt: rt, handle: handle}, nil
}

func (m *Mutex) Handle() uintptr { return m.handle }

// Lock blocks until the lock is held. It returns execution.ErrClosed if the
// program began to close before the lock could be taken (the lock is then not
// held and must not be unlocked).
func (m *Mutex) Lock() error {
	if _, err := hostLookup(m.rt, m.handle, goKindMutex); err != nil {
		return err
	}
	var ok bool
	if err := hostGuard(func() { ok = goRTMutexLock(m.handle) }); err != nil {
		return err
	}
	if !ok {
		return execution.ErrClosed
	}
	return nil
}

// TryLock takes the lock if it is free.
func (m *Mutex) TryLock() (bool, error) {
	if _, err := hostLookup(m.rt, m.handle, goKindMutex); err != nil {
		return false, err
	}
	var ok bool
	if err := hostGuard(func() { ok = goRTMutexTryLock(m.handle) }); err != nil {
		return false, err
	}
	return ok, nil
}

// Unlock releases the lock; an unlocked mutex is an error.
func (m *Mutex) Unlock() error {
	if _, err := hostLookup(m.rt, m.handle, goKindMutex); err != nil {
		return err
	}
	return hostGuard(func() { goRTMutexUnlock(m.handle) })
}

// Free removes the mutex from the table (go_mutex_free).
func (m *Mutex) Free() error {
	if _, err := hostLookup(m.rt, m.handle, goKindMutex); err != nil {
		return err
	}
	return hostFree(m.handle)
}
