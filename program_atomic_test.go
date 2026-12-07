package nyancc

import (
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"unsafe"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestAtomicLanguage(t *testing.T) {
	requireJITHost(t)
	const source = `
static _Atomic unsigned int count;
static _Atomic(int *) pointer;
static int cells[3] = { 2, 5, 7 };

unsigned int add(unsigned int iterations) {
    unsigned int sum = 0;
    while (iterations-- != 0) sum += count++;
    return sum;
}
unsigned int counter(void) { return count; }

void add_shared(_Atomic unsigned int *shared, unsigned int iterations) {
    while (iterations-- != 0) ++*shared;
}

int local_and_member(void) {
    volatile _Atomic int local = {3};
    struct { unsigned char a; _Atomic unsigned char b; unsigned char c; } s = {4, 255, 8};
    _Atomic int arr[2] = {1, 3};
    unsigned int i = 0;
    local *= (s.b = s.b + 2);
    int change = (arr[i++] += 6);
    return local + s.a + s.b + s.c + change + i*10 + arr[1]*100;
}

int dereference(void) {
    pointer = cells;
    int *before = pointer++;
    return *before * 10 + *pointer;
}

int floating(void) {
    _Atomic(double) x = 1.25;
    double old = x++;
    return x == 2.25 && old == 1.25;
}
`
	for _, entry := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(entry.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, entry.abi)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := p.Close(); err != nil {
					t.Error(err)
				}
			})
			for name, want := range map[string]uintptr{"local_and_member": 333, "dereference": 25, "floating": 1} {
				if got, err := p.Call(name); err != nil || got != want {
					t.Fatalf("%s = %d, %v, want %d", name, got, err, want)
				}
			}
			const threads, steps = 6, 2500
			start := make(chan struct{})
			var wg sync.WaitGroup
			sums := make([]uintptr, threads)
			for i := range sums {
				wg.Go(func() {
					<-start
					value, err := p.Call("add", steps)
					if err != nil {
						t.Error(err)
					}
					sums[i] = value
				})
			}
			close(start)
			wg.Wait()
			const total = threads * steps
			if got, err := p.Call("counter"); err != nil || got != total {
				t.Fatalf("counter = %d, %v, want %d", got, err, total)
			}
			var sum uintptr
			for _, partial := range sums {
				sum += partial
			}
			if want := uintptr(total * (total - 1) / 2); sum != want {
				t.Fatalf("sum of postfix results = %d, want %d", sum, want)
			}
			var shared uint32
			var pin runtime.Pinner
			pin.Pin(&shared)
			defer pin.Unpin()
			wg.Go(func() {
				if _, err := p.Call("add_shared", uintptr(unsafe.Pointer(&shared)), steps); err != nil {
					t.Error(err)
				}
			})
			for range steps {
				atomic.AddUint32(&shared, 1)
			}
			wg.Wait()
			if got := atomic.LoadUint32(&shared); got != 2*steps {
				t.Fatalf("shared Go and C atomic counter = %d, want %d", got, 2*steps)
			}
		})
	}
}
