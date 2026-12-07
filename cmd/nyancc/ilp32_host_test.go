package main

import (
	"runtime"
	"strings"
	"testing"
)

// Tests that cannot run in a GOARCH=386 process, each skipped with its reason
// (see ilp32_host_test.go in the root package).

const (
	skip386Eh    = `emitting objects for a 64-bit target needs a 64-bit Builder: unsupported in a 386 process (needs NyanJIT's native-width Builder, stage 3)`
	skip386Goasm = `Go assembly and the Go layout check are not generated for 386 yet (fail-stop)`
	skip386Cc    = `links a host executable with the build machine's cc, which is not an i386 compiler`
	skip386Lp64  = `the test hard-codes LP64 sizes (docs/PLAN-386.md)`
)

var ilp32HostSkips = map[string]string{
	"TestAllocaObjects":                   skip386Eh,
	"TestCharFlagsCompileOnlyPerTarget":   skip386Eh,
	"TestCharFlagsReachEveryMode":         skip386Eh,
	"TestCLIOldSpellings":                 skip386Eh,
	"TestGlibcHeadersCompile":             skip386Eh,
	"TestObjectInterposedLongjmpSymbols":  skip386Eh,
	"TestDriverPlatformMacrosPerTarget":   skip386Eh,
	"TestObjectDriver":                    skip386Eh,
	"TestFreestandingObjectDriver":        skip386Eh,
	"TestGoSystemStackObjectDriver":       skip386Eh,
	"TestMarkedGoDriver":                  skip386Eh,
	"TestEmitGoLayout":                    skip386Eh,
	"TestReadOnlyDataSections":            skip386Eh,
	"TestDriverRefusesGoABIOutsideTheJIT": skip386Goasm,
	"TestI386UnwindDifferential":          skip386Cc,
	"TestDriverPlatformBranches":          skip386Lp64,
}

func skipOnILP32Host(t testing.TB) {
	t.Helper()
	if runtime.GOARCH != "386" {
		return
	}
	name, _, _ := strings.Cut(t.Name(), "/")
	if reason, ok := ilp32HostSkips[name]; ok {
		t.Skip(reason)
	}
}
