//go:build linux && (amd64 || arm64 || 386)

package nyancc_test

import (
	"fmt"
	"log"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"

	"github.com/nyanjit/nyancc"
)

func examplePrograms(source string) *nyancc.Program {
	p, err := nyancc.CompileProgram([]nyancc.TranslationUnit{{
		Source:  source,
		Options: nyancc.SourceOptions{Name: "example.c", IncludeFS: nyancc.StandardHeaders()},
	}}, compile.TargetSpec{}, abi.C)
	if err != nil {
		log.Fatal(err)
	}
	return p
}

// The host produces values that a C function consumes, and a C goroutine
// produces values that the host consumes, over channels that the host made.
func ExampleMakeChan() {
	p := examplePrograms(`
#include <nyancc/go.h>
[[nyancc::go_abi]] long sum(go_chan in, int n) {
  long *v = __nyancc_alloca(sizeof *v);
  long s = 0;
  for (int i = 0; i < n; i++) { if (!go_chan_recv(in, v)) return -1; s += *v; }
  return s;
}
[[nyancc::go_abi]] void squares(go_chan out, int n) {
  long *v = __nyancc_alloca(sizeof *v);
  for (int i = 1; i <= n; i++) { *v = (long)i * i; if (!go_chan_send(out, v)) return; }
  go_chan_close(out);
}
[[nyancc::go_abi]] int start_squares(go_chan out, int n) { GO(squares, out, n); return 0; }
`)
	defer p.Close()

	in, err := nyancc.MakeChan[int64](p, 0) // the C side sees a go_chan of 8-byte elements
	if err != nil {
		log.Fatal(err)
	}
	go func() {
		for i := int64(1); i <= 10; i++ {
			in.Send(i)
		}
	}()
	total, _ := p.Call("sum", in.Handle(), 10)
	fmt.Println("C summed", total)

	out, _ := nyancc.MakeChan[int64](p, 2)
	p.Call("start_squares", out.Handle(), 5)
	for v := range out.Chan() { // the same channel as a Go chan
		fmt.Print(v, " ")
	}
	fmt.Println()
	// Output:
	// C summed 55
	// 1 4 9 16 25
}

// A pool of C goroutines is fed by a host channel; results come back on
// another. The host closes the jobs; the C side closes the results.
func ExampleProgram_NewChan() {
	p := examplePrograms(`
#include <nyancc/go.h>
[[nyancc::go_abi]] void worker(go_chan jobs, go_chan results, go_wg wg) {
  long long *j = __nyancc_alloca(8);
  while (go_chan_recv(jobs, j)) { *j = *j * 2; if (!go_chan_send(results, j)) break; }
  go_wg_done(wg);
}
[[nyancc::go_abi]] void closer(go_wg wg, go_chan results) { go_wg_wait(wg); go_chan_close(results); }
[[nyancc::go_abi]] int start_pool(go_chan jobs, go_chan results, int n) {
  go_wg wg = go_wg_make();
  go_wg_add(wg, n);
  for (int i = 0; i < n; i++) GO(worker, jobs, results, wg);
  GO(closer, wg, results);
  return n;
}
`)
	defer p.Close()

	// The untyped form: a handle, then a typed view of it.
	jobsHandle, err := p.NewChan(8, 0)
	if err != nil {
		log.Fatal(err)
	}
	resultsHandle, _ := p.NewChan(8, 16)
	jobs, _ := nyancc.ChanOf[int64](p, jobsHandle)
	results, _ := nyancc.ChanOf[int64](p, resultsHandle)

	p.Call("start_pool", jobsHandle, resultsHandle, 4)
	go func() {
		for i := int64(1); i <= 100; i++ {
			jobs.Send(i)
		}
		jobs.Close()
	}()
	sum := int64(0)
	for {
		v, ok := results.Recv()
		if !ok {
			break
		}
		sum += v
	}
	fmt.Println("sum of doubled jobs:", sum)
	// Output: sum of doubled jobs: 10100
}

// A channel that the host made keeps its Go type; C uses it by handle.
func ExampleRegisterChan() {
	p := examplePrograms(`
#include <nyancc/go.h>
[[nyancc::go_abi]] int emit(go_chan out) {
  float *v = __nyancc_alloca(sizeof *v);
  for (int i = 0; i < 3; i++) { *v = i + 0.5f; go_chan_send(out, v); }
  go_chan_close(out);
  return 0;
}
`)
	defer p.Close()
	own := make(chan float32, 3)
	c, err := nyancc.RegisterChan(p, own)
	if err != nil {
		log.Fatal(err)
	}
	p.Call("emit", c.Handle())
	for v := range own {
		fmt.Println(v)
	}
	// Output:
	// 0.5
	// 1.5
	// 2.5
}

// The host waits for a wait group that C made, after it handed the group's
// handle back.
func ExampleProgram_WaitGroup() {
	p := examplePrograms(`
#include <nyancc/go.h>
static long done;
[[nyancc::go_abi]] void work(go_wg wg) { go_sleep_ns(1000000); done++; go_wg_done(wg); }
[[nyancc::go_abi]] unsigned long start(int n) {
  go_wg wg = go_wg_make();
  go_wg_add(wg, n);
  for (int i = 0; i < n; i++) GO(work, wg);
  return wg;
}
[[nyancc::go_abi]] long finished(void) { return done; }
`)
	defer p.Close()
	h, _ := p.Call("start", 3)
	wg, err := p.WaitGroup(h)
	if err != nil {
		log.Fatal(err)
	}
	wg.Wait()
	n, _ := p.Call("finished")
	fmt.Println("finished:", n)
	// A handle of the wrong kind is an error, not a crash.
	_, err = p.Mutex(h)
	fmt.Println(err != nil)
	// Output:
	// finished: 3
	// true
}
