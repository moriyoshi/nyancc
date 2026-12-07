package nyancc

import (
	"sync"
	"testing"
)

const scratchSrc = `
[[nyancc::go_abi]] void nop(int v) { }
[[nyancc::go_abi]] int nops(int n) { for (int i = 0; i < n; i++) nop(i); return 0; }
`

func BenchmarkScratchCodeCall(b *testing.B) {
	program := goRTProgram(b, scratchSrc)
	code := program.native.codes[program.exports["nop"]]
	program.mu.RLock()
	defer program.mu.RUnlock()
	code.Call(1)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		code.Call(1)
	}
}

func BenchmarkScratchProgramCall(b *testing.B) {
	program := goRTProgram(b, scratchSrc)
	program.Call("nop", 1)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		program.Call("nop", 1)
	}
}

func BenchmarkScratchGoStmt(b *testing.B) {
	for i := 0; i < b.N; i++ {
		done := make(chan struct{})
		go func() { close(done) }()
		<-done
	}
}

func BenchmarkScratchPoolHandoffGo(b *testing.B) {
	type job struct{ done chan struct{} }
	jobs := make(chan job, 1)
	go func() {
		for j := range jobs {
			close(j.done)
		}
	}()
	for i := 0; i < b.N; i++ {
		done := make(chan struct{})
		jobs <- job{done}
		<-done
	}
	close(jobs)
}

var _ sync.Mutex

func BenchmarkScratchFanPlain(b *testing.B) {
	var wg sync.WaitGroup
	for i := 0; i < b.N; i++ {
		wg.Add(1)
		go func() { wg.Done() }()
	}
	wg.Wait()
}

func BenchmarkScratchFanGrow(b *testing.B) {
	var wg sync.WaitGroup
	for i := 0; i < b.N; i++ {
		wg.Add(1)
		go func() { goGrowStack(); wg.Done() }()
	}
	wg.Wait()
}

func BenchmarkScratchFanCall(b *testing.B) {
	program := goRTProgram(b, scratchSrc)
	code := program.native.codes[program.exports["nop"]]
	var wg sync.WaitGroup
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		wg.Add(1)
		go func() {
			goGrowStack()
			program.mu.RLock()
			code.Call(1)
			program.mu.RUnlock()
			wg.Done()
		}()
	}
	wg.Wait()
}
