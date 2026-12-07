//go:build linux && arm64

package nyancc

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
)

// The stack arguments exceed one page. Check each slot in native code,
// including the values on both sides of the page boundary.
func TestEmitObjectLargeARM64Outbound(t *testing.T) {
	const integers = 530
	const floats = 10
	var declarations, arguments, checks strings.Builder
	for i := 0; i < floats; i++ {
		fmt.Fprintf(&declarations, "double f%d, ", i)
		fmt.Fprintf(&arguments, "%d.5, ", i)
		fmt.Fprintf(&checks, "if (f%d != %d.5) bad = 1;\n", i, i)
	}
	for i := 0; i < integers; i++ {
		if i != 0 {
			declarations.WriteString(", ")
			arguments.WriteString(", ")
		}
		fmt.Fprintf(&declarations, "long a%d", i)
		fmt.Fprintf(&arguments, "%dL", 1000+i)
		fmt.Fprintf(&checks, "if (a%d != %dL) bad = 1;\n", i, 1000+i)
	}
	common := "struct Result { long first, last, status; };\n"
	source := common + fmt.Sprintf(`
extern struct Result native_fixed(%s);
extern long native_variadic(int, ...);
int generated(void) {
    struct Result r = native_fixed(%s);
    if (r.first != 1000 || r.last != 1529 || r.status != 0) return 1;
    if (native_variadic(%d, %s) != 0) return 2;
    return 0;
}
`, declarations.String(), arguments.String(), integers, arguments.String())
	caller := common + fmt.Sprintf(`
extern int generated(void);
struct Result native_fixed(%s) {
    long bad = 0;
    %s
    struct Result r = {a0, a529, bad};
    return r;
}
long native_variadic(int count, ...) {
    __builtin_va_list ap;
    __builtin_va_start(ap, count);
    long bad = 0;
    for (int i = 0; i < %d; i++)
        if (__builtin_va_arg(ap, double) != i + 0.5) bad = 1;
    for (int i = 0; i < count; i++)
        if (__builtin_va_arg(ap, long) != 1000 + i) bad = 1;
    __builtin_va_end(ap);
    return bad;
}
int main(void) { return generated(); }
`, declarations.String(), checks.String(), floats)
	dir := t.TempDir()
	object := writeObjectFixture(t, dir, "generated.o", source, abi.C)
	callerPath := filepath.Join(dir, "caller.c")
	if err := os.WriteFile(callerPath, []byte(caller), 0600); err != nil {
		t.Fatal(err)
	}
	linkObjectFixtures(t, dir, callerPath, object)
}
