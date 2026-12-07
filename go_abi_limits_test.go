package nyancc

import (
	"runtime"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
)

// The front end holds no backend limits: the root fills them into the Target
// from nyanjit's abi package, for every architecture.
func effectiveArch(a string) string {
	if a == "" {
		return runtime.GOARCH
	}
	return a
}

func TestGoABILimitsMatchBackend(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64", "386", "riscv64", "loong64", "ppc64le", ""} {
		target := frontendTarget(arch)
		if got, want := target.GoABIEntryArguments(), abi.MaxArgumentsFor(effectiveArch(arch)); got != want {
			t.Errorf("%s: GoABIEntryArguments() = %d, abi.MaxArgumentsFor = %d", arch, got, want)
		}
		if got, want := target.GoABICallArguments(), abi.MaxGoCallArgumentsFor(effectiveArch(arch)); got != want {
			t.Errorf("%s: GoABICallArguments() = %d, abi.MaxGoCallArgumentsFor = %d", arch, got, want)
		}
	}
	if abi.MaxArguments() != frontendTarget("").GoABIEntryArguments() || abi.MaxGoCallArguments() != frontendTarget("").GoABICallArguments() {
		t.Error("host limits differ from abi.MaxArguments and abi.MaxGoCallArguments")
	}
}
