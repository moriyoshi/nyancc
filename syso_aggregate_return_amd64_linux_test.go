//go:build linux && amd64

package nyancc

import (
	"path/filepath"
	"testing"

	"github.com/moriyoshi/nyanjit/compile"
)

func TestSysoMixedAggregateSignatures(t *testing.T) {
	sysroot := sysoTestSysroot(t)
	for _, tc := range []struct {
		name, source string
	}{
		{"argument", `struct mixed { long a; float b; float c; }; extern "Go" long Entry(struct mixed x) { return x.a; }`},
		{"double_return", `struct mixed { long a; double b; }; extern "Go" struct mixed Entry(struct mixed x) { return x; }`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := EmitSysoPackage(t.Context(), TranslationUnit{Source: tc.source + "\n"}, compile.TargetSpec{}, SysoOptions{Output: filepath.Join(t.TempDir(), "native"), Package: "native", Sysroot: sysroot})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
