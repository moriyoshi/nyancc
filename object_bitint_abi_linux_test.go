//go:build linux && (amd64 || arm64)

package nyancc

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
)

// GCC does not necessarily support _BitInt. Its same-size scalar types let us
// independently exercise the register and stack transport; the C fixture uses
// only values whose machine representation is canonical for the bit width.
func TestObjectBitIntNativeInterop(t *testing.T) {
	const source = `
extern signed char native5(signed _BitInt(5));
extern unsigned short native13(unsigned _BitInt(13));
extern long native33(signed _BitInt(33));
extern signed _BitInt(13) native_stack(long,long,long,long,long,long,long,long,signed _BitInt(13));
signed _BitInt(5) nyancc5(signed _BitInt(5) x) { return native5(x) + 1; }
unsigned _BitInt(13) nyancc13(unsigned _BitInt(13) x) { return native13(x) + 1; }
signed _BitInt(33) nyancc33(signed _BitInt(33) x) { return native33(x) + 1; }
signed _BitInt(13) nyancc_stack(long a,long b,long c,long d,long e,long f,long g,long h,signed _BitInt(13) x) {
    return native_stack(a,b,c,d,e,f,g,h,x) + 1;
}
`
	const native = `
extern signed char nyancc5(signed char);
extern unsigned short nyancc13(unsigned short);
extern long nyancc33(long);
extern short nyancc_stack(long,long,long,long,long,long,long,long,short);
signed char native5(signed char x) { return x == -7 ? -8 : 0; }
unsigned short native13(unsigned short x) { return x == 8190 ? 8190 : 0; }
long native33(long x) { return x == -4294967295L ? -4294967295L : 0; }
short native_stack(long a,long b,long c,long d,long e,long f,long g,long h,short x) {
    return a==1 && b==2 && c==3 && d==4 && e==5 && f==6 && g==7 && h==8 && x==-1000 ? -1000 : 0;
}
int main(void) {
    return !(nyancc5(-7)==-7 && nyancc13(8190)==8191 && nyancc33(-4294967295L)==-4294967294L && nyancc_stack(1,2,3,4,5,6,7,8,-1000)==-999);
}
`
	dir := t.TempDir()
	object := writeObjectFixture(t, dir, "bitint.o", source, abi.C)
	path := filepath.Join(dir, "native.c")
	if err := os.WriteFile(path, []byte(native), 0600); err != nil {
		t.Fatal(err)
	}
	linkObjectFixtures(t, dir, path, object)
}
