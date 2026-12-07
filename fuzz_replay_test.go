//go:build linux && (amd64 || arm64)

package nyancc

// Replays one saved fuzz program (NYANCC_FUZZ_KEEP output) through the entry
// ABIs: NYANCC_FUZZ_REPLAY=file.c [NYANCC_FUZZ_REPLAY_NAMES=f0,f1,...]. It
// prints the result of every function so a failure can be triaged and
// minimized on a host without gcc.

import (
	"github.com/moriyoshi/nyanjit/backend/abi"
	"os"
	"strings"
	"testing"
)

func TestFuzzReplay(t *testing.T) {
	path := os.Getenv("NYANCC_FUZZ_REPLAY")
	if path == "" {
		t.Skip("NYANCC_FUZZ_REPLAY not set")
	}
	requireJITHost(t)
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	names := fzxNames(5)
	if v := os.Getenv("NYANCC_FUZZ_REPLAY_NAMES"); v != "" {
		names = strings.Split(v, ",")
	}
	res, err := fzxNyancc(fuzzBatch{source: string(src), names: names})
	if err != nil {
		t.Fatalf("nyancc: %v", err)
	}
	t.Logf("results: %v", res)
}

// TestFuzzReplayTwice runs a saved returns-twice corpus (NYANCC_FUZZ_REPLAY)
// with the precise and the blunt memory rule and reports every case on which
// they differ.
func TestFuzzReplayTwice(t *testing.T) {
	path := os.Getenv("NYANCC_FUZZ_REPLAY")
	if path == "" {
		t.Skip("NYANCC_FUZZ_REPLAY not set")
	}
	requireJITHost(t)
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	names, precise := runCorpus(t, string(src), false, abi.C)
	_, blunt := runCorpus(t, string(src), true, abi.C)
	for _, n := range names {
		if precise[n] != blunt[n] {
			t.Errorf("%s: precise %d, blunt %d", n, precise[n], blunt[n])
		}
	}
}
