//go:build linux && (amd64 || arm64)

package nyancc

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
)

// Automatic storage between 2 KiB (the inline limit) and 4 KiB goes through
// the object frame trampoline. The amd64 trampoline once compared its probe
// operands the wrong way round and ran off the stack in this size range.
func TestEmitObjectFrameTrampolineSizes(t *testing.T) {
	const callee = `
long fill(long n) {
  long a[%d];
  for (int i = 0; i < %d; i++) a[i] = n + i;
  return a[0] + a[%d - 1];
}
`
	const caller = `
extern long fill(long);
int main(void) { return fill(3) == 3 + (3 + SIZE - 1) ? 0 : 1; }
`
	for _, n := range []int{300, 400, 511, 512, 513, 700} {
		dir := t.TempDir()
		src := fmt.Sprintf(callee, n, n, n)
		object := writeObjectFixture(t, dir, "fill.o", src, abi.C)
		mainPath := filepath.Join(dir, "main.c")
		body := "#define SIZE " + strconv.Itoa(n) + "\n" + caller
		if err := os.WriteFile(mainPath, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		linkObjectFixtures(t, dir, mainPath, object)
	}
}
