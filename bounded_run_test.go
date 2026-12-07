package nyancc

import (
	"bytes"
	"testing"
	"time"
)

// runBoundedLimit is the time a generated program may run (scaled on slow hosts).
func runBoundedLimit() time.Duration { return 60 * time.Second * slowFactor() }

// runBounded runs the program at path with args and returns its standard
// output. A run past the limit is killed and reported as an error.
func runBounded(t testing.TB, path string, args ...string) ([]byte, error) {
	t.Helper()
	cmd, ctx, cancel := boundedCommand(runBoundedLimit(), path, args...)
	defer cancel()
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if ctx.Err() != nil {
		return out.Bytes(), ctx.Err()
	}
	return out.Bytes(), err
}

// TestRunBoundedKillsLoop checks that a program that never ends is killed
// together with its children.
func TestRunBoundedKillsLoop(t *testing.T) {
	cmd, ctx, cancel := boundedCommand(300*time.Millisecond, "/bin/sh", "-c", "while :; do :; done")
	defer cancel()
	start := time.Now()
	err := cmd.Run()
	if err == nil || ctx.Err() == nil {
		t.Fatalf("a looping program was not stopped: err=%v ctx=%v", err, ctx.Err())
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("took %v to stop", d)
	}
}
