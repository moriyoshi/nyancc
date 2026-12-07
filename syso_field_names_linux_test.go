//go:build linux && (amd64 || arm64)

package nyancc

import (
	"path/filepath"
	"testing"

	"github.com/moriyoshi/nyanjit/compile"
)

func TestSysoFieldNamesRoundTrip(t *testing.T) {
	const source = `
struct pair { int value; int Value; int Value_; int _x; };
struct special { signed _BitInt(13) bits; signed _BitInt(13) Bits; long double wide; long double Wide; };
extern "Go" struct pair Echo(struct pair x) { return x; }
extern "Go" struct special Special(struct special x) { return x; }
`
	const caller = `package main
import "fixture/native"
func main() {
 p := native.Echo(native.NyanccStruct0{Value: 1, Value__: 2, Value_: 3, Field5f78: 4})
 if p.Value != 1 || p.Value__ != 2 || p.Value_ != 3 || p.Field5f78 != 4 { panic("field values") }
 s := native.Special(native.NyanccStruct1{Bits: 8191, Bits_: 8190})
 if s.Bits != -1 || s.Bits_ != -2 { panic("bit precise values") }
}
`
	dir := t.TempDir()
	if err := EmitSysoPackage(t.Context(), TranslationUnit{Source: source}, compile.TargetSpec{}, SysoOptions{Output: filepath.Join(dir, "native"), Package: "native", Sysroot: sysoTestSysroot(t)}); err != nil {
		t.Fatal(err)
	}
	runSysoCaller(t, dir, caller)
}
