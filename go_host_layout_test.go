package nyancc

// Layout assumptions of the unsafe channel views in go_host.go.
//
// Chan[T] and RegisterChan view one runtime channel (an *hchan) as a chan of a
// different pointer-free element type of the same size, with no copy and no
// adapter goroutine. That is sound only while the Go runtime keeps these
// facts: a chan value is one pointer to the hchan; chansend and chanrecv move
// elemsize bytes with the element type the hchan was made with, not with the
// type of the view; and a buffer of a pointer-free element type is noscan, so
// the collector never reads its contents as pointers. These tests check each
// fact on the running Go release, so a runtime change fails here, with the
// Go version in the message, and not as corrupted data in a user's program.

import (
	"math"
	"reflect"
	"runtime"
	"testing"
	"unsafe"
)

func layoutFail(t *testing.T, format string, args ...any) {
	t.Helper()
	t.Errorf("Go "+runtime.Version()+" "+runtime.GOARCH+": the unsafe channel view assumption no longer holds: "+format, args...)
}

// A chan value is exactly one pointer.
func TestChanViewIsOnePointer(t *testing.T) {
	if got := unsafe.Sizeof(chan uint32(nil)); got != unsafe.Sizeof(uintptr(0)) {
		layoutFail(t, "a chan value is %d bytes, not a pointer", got)
	}
	ch := make(chan uint32, 3)
	if chanPointer(ch) == nil {
		layoutFail(t, "chanPointer is nil for a live channel")
	}
	v := chanView[[4]byte](chanPointer(ch))
	if len(v) != 0 || cap(v) != 3 {
		layoutFail(t, "a view has len %d cap %d, want 0 and 3", len(v), cap(v))
	}
	ch <- 1
	if len(v) != 1 || len(ch) != 1 {
		layoutFail(t, "len differs between views: %d and %d", len(v), len(ch))
	}
	close(v)
	if _, ok := <-ch; !ok {
		layoutFail(t, "a value sent before close was lost")
	}
	if _, ok := <-ch; ok {
		layoutFail(t, "close through a view did not close the original")
	}
}

// Elements keep their bytes across views of different types of one size.
func TestChanViewMovesBytes(t *testing.T) {
	type pair struct{ a, b uint16 }
	type quad struct{ a, b, c, d uint8 }

	f := make(chan float32, 4)
	u := chanView[uint32](chanPointer(f))
	p := chanView[pair](chanPointer(f))
	q := chanView[quad](chanPointer(f))
	b := chanView[[4]byte](chanPointer(f))
	f <- 1.5
	got := <-u
	if got != math.Float32bits(1.5) {
		layoutFail(t, "float32 1.5 read as uint32 is %#x, want %#x", got, math.Float32bits(1.5))
	}
	u <- 0x04030201
	if x := <-b; x != [4]byte{1, 2, 3, 4} {
		layoutFail(t, "uint32 0x04030201 read as [4]byte is %v (this test assumes little endian)", x)
	}
	p <- pair{0x0201, 0x0403}
	if x := <-q; x != (quad{1, 2, 3, 4}) {
		layoutFail(t, "pair read as quad is %v", x)
	}
	q <- quad{9, 8, 7, 6}
	if x := <-u; x != 0x06070809 {
		layoutFail(t, "quad read as uint32 is %#x", x)
	}

	// 8 bytes: a float64 and a struct, and a 16-byte array channel.
	d := make(chan float64, 2)
	du := chanView[uint64](chanPointer(d))
	d <- -2.5
	if x := <-du; x != math.Float64bits(-2.5) {
		layoutFail(t, "float64 read as uint64 is %#x", x)
	}
	big := make(chan [16]byte, 2)
	type rec struct{ a, b uint64 }
	br := chanView[rec](chanPointer(big))
	br <- rec{0x1122334455667788, 0x99aabbccddeeff00}
	x := <-big
	if x != [16]byte{0x88, 0x77, 0x66, 0x55, 0x44, 0x33, 0x22, 0x11, 0x00, 0xff, 0xee, 0xdd, 0xcc, 0xbb, 0xaa, 0x99} {
		layoutFail(t, "rec read as [16]byte is %x", x)
	}
}

// The reflect-built path of hostCanonical (sizes without a typed fast path)
// shares the channel with a typed view of the same size.
func TestChanViewSlowSizes(t *testing.T) {
	const size = 33
	type blob struct{ b [size]byte }
	ch := make(chan blob, 2)
	canon := hostCanonical(nil, chanPointer(ch), size, 2)
	if canon.slow == nil {
		layoutFail(t, "size %d has a typed fast path, the test needs a size without one", size)
		return
	}
	var in blob
	for i := range in.b {
		in.b[i] = byte(i + 1)
	}
	ch <- in
	v, ok := canon.slow.cv.Recv()
	if !ok || v.Len() != size {
		layoutFail(t, "reflect receive on the shared channel: ok=%v len=%d", ok, v.Len())
		return
	}
	for i := 0; i < size; i++ {
		if byte(v.Index(i).Uint()) != byte(i+1) {
			layoutFail(t, "byte %d is %d, want %d", i, v.Index(i).Uint(), i+1)
			return
		}
	}
	// And the other direction.
	arr := reflect.New(canon.slow.vt).Elem()
	for i := 0; i < size; i++ {
		arr.Index(i).SetUint(uint64(200 - i))
	}
	canon.slow.cv.Send(arr)
	got := <-ch
	for i := 0; i < size; i++ {
		if got.b[i] != byte(200-i) {
			layoutFail(t, "byte %d is %d, want %d", i, got.b[i], 200-i)
			return
		}
	}
}

// A pointer-free buffer is never scanned: elements whose bytes look like
// pointers to freed or invalid memory survive collections.
func TestChanViewBufferIsNoscan(t *testing.T) {
	ch := make(chan uint64, 1024)
	v := chanView[[8]byte](chanPointer(ch))
	garbage := []uint64{
		0xdeadbeefdeadbeef,
		0x00007f0000000010,
		uint64(uintptr(unsafe.Pointer(new(int)))) + 1<<40,
		0xc000000000000001,
		0x1,
	}
	for i := 0; i < 1000; i++ {
		ch <- garbage[i%len(garbage)]
	}
	for i := 0; i < 5; i++ {
		runtime.GC()
	}
	for i := 0; i < 1000; i++ {
		x := <-v
		want := garbage[i%len(garbage)]
		if got := *(*uint64)(unsafe.Pointer(&x[0])); got != want {
			layoutFail(t, "element %d is %#x, want %#x", i, got, want)
			return
		}
	}
}

// Types that hold pointers are refused (the other half of the soundness
// argument), for every kind the view could be confused with.
func TestPointerFreeCheck(t *testing.T) {
	for _, tc := range []struct {
		typ  reflect.Type
		want bool
	}{
		{reflect.TypeFor[int32](), true},
		{reflect.TypeFor[[3]float64](), true},
		{reflect.TypeFor[struct {
			a int8
			b [2]uint16
		}](), true},
		{reflect.TypeFor[uintptr](), true},
		{reflect.TypeFor[string](), false},
		{reflect.TypeFor[[]byte](), false},
		{reflect.TypeFor[map[int]int](), false},
		{reflect.TypeFor[*int](), false},
		{reflect.TypeFor[unsafe.Pointer](), false},
		{reflect.TypeFor[any](), false},
		{reflect.TypeFor[chan int](), false},
		{reflect.TypeFor[func()](), false},
		{reflect.TypeFor[struct{ p *int }](), false},
		{reflect.TypeFor[[2]struct{ s string }](), false},
	} {
		if got := pointerKind(tc.typ) == ""; got != tc.want {
			t.Errorf("pointerKind(%v) says pointer-free=%v, want %v", tc.typ, got, tc.want)
		}
	}
}
