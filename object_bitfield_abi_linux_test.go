//go:build linux && (amd64 || arm64)

package nyancc

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
)

// Exercise the layout and register classification on both sides of a native C
// call. The host C compiler owns the caller and the external transform.
func TestObjectBitFieldNativeInterop(t *testing.T) {
	const source = `
struct B { unsigned char tag; signed int a:7; unsigned long b:31; unsigned int c:13; unsigned char end; };
extern struct B native_transform(struct B);
struct B nyancc_transform(struct B x) {
    x = native_transform(x);
    x.a -= 2;
    x.b += 3;
    x.c += 5;
    return x;
}
`
	const native = `
struct B { unsigned char tag; signed int a:7; unsigned long b:31; unsigned int c:13; unsigned char end; };
extern struct B nyancc_transform(struct B);
struct B native_transform(struct B x) {
    if (x.tag != 17 || x.a != -19 || x.b != 0x12345 || x.c != 4111 || x.end != 61) x.tag = 0;
    x.a += 1;
    x.b += 2;
    x.c += 4;
    return x;
}
int main(void) {
    struct B x = {17, -19, 0x12345, 4111, 61};
    struct B y = nyancc_transform(x);
    return !(y.tag == 17 && y.a == -20 && y.b == 0x1234a && y.c == 4120 && y.end == 61);
}
`
	dir := t.TempDir()
	object := writeObjectFixture(t, dir, "bitfield.o", source, abi.C)
	path := filepath.Join(dir, "native.c")
	if err := os.WriteFile(path, []byte(native), 0600); err != nil {
		t.Fatal(err)
	}
	linkObjectFixtures(t, dir, path, object)
}
