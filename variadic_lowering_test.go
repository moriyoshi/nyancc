package nyancc

import (
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/ir"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func TestVariadicCallRegisterClasses(t *testing.T) {
	unit, err := parseUnitTest(t, `double v(float, ...); double f(float x) { return v(x, x); }`)
	if err != nil {
		t.Fatal(err)
	}
	targets := map[*frontend.IntFunctionDecl]string{unit.Declarations[0]: "v"}
	for _, tc := range []struct {
		arch       string
		trailingFP bool
	}{
		{"amd64", true}, {"arm64", true}, {"riscv64", false}, {"loong64", false},
	} {
		t.Run(tc.arch, func(t *testing.T) {
			lowered, err := lowerIntFunction(unit.Declarations[1].Definition, targets, nil, tc.arch)
			if err != nil {
				t.Fatal(err)
			}
			for _, ins := range lowered.program.Instructions() {
				if ins.Op != ir.OpCallC {
					continue
				}
				sig := ins.Signature
				if sig == nil || len(sig.Params) != 2 || len(sig.Results) != 1 ||
					sig.Results[0] != (abi.Word{Kind: abi.WordFloat, Bits: 64}) ||
					sig.Params[0].Kind != abi.WordFloat || (sig.Params[1].Kind == abi.WordFloat) != tc.trailingFP {
					t.Errorf("unexpected FP argument and result placement %+v", sig)
				}
				return
			}
			t.Fatal("missing C call")
		})
	}
	if _, err := lowerIntFunction(unit.Declarations[1].Definition, targets, nil, "ppc64le"); err == nil || !strings.Contains(err.Error(), "parameter save area") {
		t.Fatalf("unexpected ELFv2 lowering result: %v", err)
	}
}
