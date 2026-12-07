package nyancc

import (
	"runtime"
	"slices"
	"unsafe"
)

// The code ranges the JIT's unwind library tests return addresses against
// (library/unwind.c, NYANCC_RANGES_TABLE; docs/DESIGN-unwind.md, "Boundaries").
//
// Each Program maps its functions one at a time, so the ranges of its own
// functions are several and unrelated. The host publishes them in a pinned
// table after binding: the header the library reads as the object
// __nyancc_code_ranges (eight words) and two arrays of (start, end) pairs sorted
// by address, the functions of the program and the other nyancc-generated code
// (entries, adapters, library functions), which a boundary message names a
// gateway. Each Program has its own table because it has its own copy of the
// library and so its own chain: code of another Program is native code to
// this one, and a function entered from it pushes a boundary record.

const chainRangesMagic = 0x6a616f72616e6765

type chainRanges struct {
	header     []uint64
	body, gate []uint64
	pin        runtime.Pinner
}

func newChainRanges() *chainRanges {
	r := &chainRanges{header: make([]uint64, 8)}
	r.pin.Pin(&r.header[0])
	return r
}

func (r *chainRanges) address() uintptr {
	return uintptr(unsafe.Pointer(&r.header[0]))
}

// address range of generated code: [start, end).
type codeRange struct{ start, end uint64 }

func flattenRanges(ranges []codeRange) []uint64 {
	slices.SortFunc(ranges, func(a, b codeRange) int {
		if a.start < b.start {
			return -1
		}
		if a.start > b.start {
			return 1
		}
		return 0
	})
	out := make([]uint64, 0, 2*len(ranges))
	for _, r := range ranges {
		out = append(out, r.start, r.end)
	}
	return out
}

// publish fills the table. The ranges must not overlap.
func (r *chainRanges) publish(body, gate []codeRange) {
	r.body, r.gate = flattenRanges(body), flattenRanges(gate)
	for _, words := range [][]uint64{r.body, r.gate} {
		if len(words) != 0 {
			r.pin.Pin(&words[0])
		}
	}
	h := r.header
	if len(r.body) != 0 {
		n := uint64(len(r.body) / 2)
		ptr := uint64(uintptr(unsafe.Pointer(&r.body[0])))
		lo, hi := r.body[0], r.body[len(r.body)-1]
		h[0], h[1], h[2], h[6], h[7] = ptr, n, chainRangesMagic^ptr^n^lo^hi, lo, hi
	}
	if len(r.gate) != 0 {
		n := uint64(len(r.gate) / 2)
		ptr := uint64(uintptr(unsafe.Pointer(&r.gate[0])))
		lo, hi := r.gate[0], r.gate[len(r.gate)-1]
		h[3], h[4], h[5] = ptr, n, chainRangesMagic^ptr^n^lo^hi
	}
}

func (r *chainRanges) close() error {
	r.pin.Unpin()
	return nil
}
