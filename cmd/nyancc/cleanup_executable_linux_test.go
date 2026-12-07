//go:build linux

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The cleanup attribute, parameter clean-ups, nyancc::scope and nyancc::defer in
// executables written by -o: hosted, where the VLA's heap release is also
// exercised, and freestanding with no libc.
const cleanupExecutableBody = `
static unsigned long trace;
static void note(int *p) { trace = trace * 10 + (unsigned long)*p; }
static void vlanote(int (*p)[]) { trace = trace * 10 + 8; }
static int run(int k, int n [[nyancc::cleanup(note)]]) {
    [[nyancc::cleanup(note)]] int a = 1;
    int v[n + 1] __attribute__((cleanup(vlanote)));
    v[0] = 0;
    [[nyancc::defer]] trace = trace * 10 + 9;
    for (int i = 0; i < 3; i++) {
        [[nyancc::scope]] for ([[nyancc::cleanup(note)]] int c = 4; c; c = 0) {
            if (i == 0) continue;
            if (k == i) return 7;
        }
    }
    return 0;
}
`

func TestCleanupExecutables(t *testing.T) {
	driver := freestandingTestCompiler(t)
	// Digits in the order the clean-ups run: i=0 continue (4), i=1 loop ends
	// with c == 0 (0), i=2 return (4), then defer 9, VLA 8, a 1, parameter 3.
	for _, tc := range []struct {
		name, source string
		flags        []string
		status       int
	}{
		{"hosted", cleanupExecutableBody + `
int main(void) { return run(2, 3) == 7 && trace == 4049813ul ? 0 : 1; }
`, nil, 0},
		{"freestanding", cleanupExecutableBody + `
int _start(void) { return run(2, 3) == 7 && trace == 4049813ul ? 42 : 1; }
`, []string{"-ffreestanding", "-nostdlib"}, 42},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "hosted" {
				// Needs the target's C startup objects and libraries.
				crt, err := exec.Command(driver, "-print-file-name=Scrt1.o").Output()
				if err != nil {
					t.Skipf("could not locate C startup objects: %v", err)
				}
				if _, err := os.Stat(strings.TrimSpace(string(crt))); err != nil {
					t.Skipf("C startup object unavailable: %v", err)
				}
			}
			dir := t.TempDir()
			source := writeExecutableTestSource(t, dir, "c.c", tc.source)
			image := filepath.Join(dir, "image")
			var stdout, stderr bytes.Buffer
			args := append(append([]string{}, tc.flags...), "-o", image, "-cc", driver, source)
			if status := run(args, &stdout, &stderr); status != 0 {
				t.Fatalf("compile returned %d, stdout %q, stderr %q", status, &stdout, &stderr)
			}
			if status := runFreestandingImage(t, image); status != tc.status {
				t.Errorf("image returned %d, want %d", status, tc.status)
			}
		})
	}
}
