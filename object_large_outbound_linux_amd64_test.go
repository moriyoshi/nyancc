//go:build linux && amd64

package nyancc

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
)

func TestEmitObjectLargeAMD64Outbound(t *testing.T) {
	const source = `
struct Big { _Alignas(64) unsigned char bytes[8192]; };
struct Pair { long integer; double fraction; };
extern struct Pair native_mixed(struct Big, long, long, long, long, long, long, long, double, double);
extern double native_variadic(int, ...);
extern long double native_long_double(struct Big);
int generated(struct Big *p) {
    struct Pair r = native_mixed(*p, 1, 2, 3, 4, 5, 6, 7, 0.5, 0.75);
    if (r.integer != 62 || r.fraction != 1.25) return 1;
    if (native_variadic(5, 0.5, *p, 0.75, 7L) != 47.25) return 2;
    if (native_long_double(*p) != 23.25L) return 3;
    return 0;
}
`
	const caller = `
struct Big { _Alignas(64) unsigned char bytes[8192]; };
struct Pair { long integer; double fraction; };
extern int generated(struct Big *);
struct Pair native_mixed(struct Big b, long a, long c, long d, long e, long f, long g, long spilled, double x, double y) {
    struct Pair r = {b.bytes[0]+b.bytes[8191]+a+c+d+e+f+g+spilled, x+y};
    if ((unsigned long)&b % 64) r.integer = -1;
    return r;
}
double native_variadic(int marker, ...) {
    __builtin_va_list ap;
    __builtin_va_start(ap, marker);
    double a = __builtin_va_arg(ap, double);
    struct Big b = __builtin_va_arg(ap, struct Big);
    double c = __builtin_va_arg(ap, double);
    long tail = __builtin_va_arg(ap, long);
    __builtin_va_end(ap);
    if ((unsigned long)&b % 64) return -1;
    return marker+a+b.bytes[0]+b.bytes[8191]+c+tail;
}
long double native_long_double(struct Big b) { return b.bytes[8191] + 0.25L; }
int main(void) {
    struct Big b = {0};
    b.bytes[0] = 11; b.bytes[8191] = 23;
    return generated(&b);
}
`
	dir := t.TempDir()
	object := writeObjectFixture(t, dir, "generated.o", source, abi.C)
	callerPath := filepath.Join(dir, "caller.c")
	if err := os.WriteFile(callerPath, []byte(caller), 0600); err != nil {
		t.Fatal(err)
	}
	linkObjectFixtures(t, dir, callerPath, object)
}
