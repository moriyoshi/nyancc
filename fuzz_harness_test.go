package nyancc

// Shared harness for the round-4 differential fuzzers (fuzz_stmt_test.go,
// fuzz_call_test.go, fuzz_float_test.go, fuzz_atomic_test.go). A generated
// program is a set of functions f0..fN returning int. gcc 13 -std=c2x is the
// oracle; nyancc must agree through the C entry ABI and, while the process-wide
// Go registration budget lasts, the Go entry ABI.

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

var fuzzGoDisabled bool

// fzxExtraFlavors adds further output modes to every fuzzed batch; each one
// returns results keyed by flavor name (see audit_r6_emit_fuzz_test.go).
var fzxExtraFlavors []func(fuzzBatch) (map[string][]int32, error)

// fzxNyanccOverride, when set, is the source nyancc compiles in place of the gcc source.
var fzxNyanccOverride string

type fzxStats struct {
	programs, gccFaults int
	failures            int
	limits              int // skipped: a documented nyanjit limit (frame size, Go adapter)
	folds               int // compared: gcc folded a case wrongly and nyancc agrees with unfolded gcc
}

// skipped is the number of programs that were not (or only partly) compared.
func (st *fzxStats) skipped() int { return st.gccFaults + st.limits }

// report logs the coverage of a fuzzer and fails it when most programs were
// skipped, so that a broken generator or gcc flag cannot hide as passes.
func (st *fzxStats) report(t *testing.T, name string) {
	t.Helper()
	t.Logf("%s: programs %d, compared %d, skipped %d (gcc faults %d, nyanjit limits %d), gcc folding faults %d, failures %d",
		name, st.programs, st.programs-st.skipped(), st.skipped(), st.gccFaults, st.limits, st.folds, st.failures)
	if st.programs >= 20 && st.skipped()*2 > st.programs {
		t.Errorf("%s: %d of %d programs were skipped; the fuzzer compares too little", name, st.skipped(), st.programs)
	}
}

// fzxIsNyanjitLimit reports whether err is a documented nyanjit capacity limit
// (a frame beyond the 4096-byte foreign budget, about 512 values live across
// calls) rather than a defect: the program is skipped and counted.
func fzxIsNyanjitLimit(err error) bool {
	return errors.Is(err, compile.ErrStackRequired) || strings.Contains(err.Error(), "stack limit")
}

// fzxNyancc runs every function through the entry ABIs.
func fzxNyancc(b fuzzBatch) (map[string][]int32, error) {
	out := map[string][]int32{}
	for _, flavor := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		if flavor.name == "Go" {
			// Every function of the program is registered, not only those called.
			cost := strings.Count(b.source, "\n}")
			if fuzzGoDisabled || fuzzGoFuncs+cost > 2000 {
				continue
			}
			fuzzGoFuncs += cost
		}
		prog, err := CompileProgram([]TranslationUnit{{Source: b.source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, flavor.abi)
		if err != nil && flavor.name == "Go" && strings.Contains(err.Error(), "budget exhausted") {
			fuzzGoDisabled = true
			continue
		}
		if err != nil && flavor.name == "Go" && strings.Contains(err.Error(), "exceeds backend limits") {
			// Go entries with more than eight float-bearing arguments are a known
			// limit of the Go ABI adapter; the C entry still runs.
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", flavor.name, err)
		}
		for _, n := range b.names {
			got, err := prog.Call(n)
			if err != nil {
				prog.Close()
				return nil, fmt.Errorf("%s call %s: %w", flavor.name, n, err)
			}
			out[flavor.name] = append(out[flavor.name], int32(got))
		}
		prog.Close()
	}
	for _, extra := range fzxExtraFlavors {
		more, err := extra(b)
		if err != nil {
			return nil, err
		}
		for name, values := range more {
			out[name] = values
		}
	}
	fzxDump(b, out)
	return out, nil
}

// fzxDump appends one line per program and entry ABI to the file named by
// NYANCC_FUZZ_DUMP: a hash of the source and the hash of every function result.
// Diffing the files of two targets shows target-dependent results.
func fzxDump(b fuzzBatch, out map[string][]int32) {
	path := os.Getenv("NYANCC_FUZZ_DUMP")
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	src := sha256.Sum256([]byte(b.source))
	for _, flavor := range []string{"C", "Go"} {
		if got, ok := out[flavor]; ok {
			fmt.Fprintf(f, "%x %s %x\n", src[:6], flavor, sha256.Sum256([]byte(fmt.Sprint(got))))
		}
	}
}

// fzxCompare checks one batch against gcc. A gcc compile failure or crash is
// counted as a gcc fault and the batch is skipped.
//
// alt, when not empty, is a variant of the source that gcc evaluates without
// constant folding (literal leaves behind volatile objects). gcc folds some
// expressions in ways that ignore the dynamic rounding mode (exact zero sums
// and differences); a mismatch that disappears against alt is a gcc fault.
func fzxCompare(t *testing.T, st *fzxStats, b fuzzBatch, alt string, gccExtra ...string) {
	t.Helper()
	st.programs++
	dump := func() string {
		if dir := os.Getenv("NYANCC_FUZZ_KEEP"); dir != "" {
			p := filepath.Join(dir, strings.ReplaceAll(t.Name(), "/", "_")+".c")
			os.WriteFile(p, []byte(b.source), 0o644)
			return "program saved to " + p
		}
		return "program:\n" + b.source
	}
	var want []int32
	if gccErr == nil {
		var err error
		want, err = runGccBatch(t, b, gccExtra...)
		if err != nil {
			st.gccFaults++
			t.Logf("gcc fault (skipped): %.600v", err)
			return
		}
	}
	jb := b
	if fzxNyanccOverride != "" {
		jb.source = fzxNyanccOverride
	}
	res, err := fzxNyancc(jb)
	if err != nil && fzxIsNyanjitLimit(err) {
		st.limits++
		t.Logf("nyanjit limit (skipped): %.300v", err)
		return
	}
	if err != nil {
		st.failures++
		t.Errorf("nyancc: %v\n%s", err, dump())
		return
	}
	if want == nil {
		return
	}
	for flavor, got := range res {
		for i := range want {
			if i < len(got) && got[i] != want[i] {
				if alt != "" && i < len(b.names)-8 {
					ab := b
					ab.source = alt
					if aw, err := runGccBatch(t, ab, gccExtra...); err == nil && aw[i] == got[i] {
						st.folds++
						t.Logf("gcc folding fault in %s (nyancc agrees with unfolded gcc)", b.names[i])
						continue
					}
				}
				st.failures++
				t.Errorf("nyancc(%s) %s = %d, gcc %d\n%s", flavor, b.names[i], got[i], want[i], dump())
				return
			}
		}
	}
}

func fzxNames(n int) []string {
	var s []string
	for i := 0; i < n; i++ {
		s = append(s, fmt.Sprintf("f%d", i))
	}
	return s
}

var _ = strings.Builder{}
