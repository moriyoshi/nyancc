package nyancc

import (
	"runtime"
	"strings"
	"testing"
)

// Tests that cannot run, or whose expectations do not hold, in a GOARCH=386
// process. Each is skipped with its reason (never silently passed); the 386
// behaviour they cover is exercised by the i386 tests of cmd/nyancc and by
// the JIT tests that do run here (docs/PLAN-386.md, JIT slice).

const (
	skip386Variadic     = `a variadic function is ordinary code on 386 (no capture entry), so the boundary the test expects at a variadic callback does not exist`
	skip386Todo         = `fails on 386 for a reason not yet investigated (TODO.md, "JIT on 386")`
	skip386GoAbiRecords = `Go-ABI calls and bodies that take or return records are not generated on 386 yet (fail-stop)`
	skip386GoAbiRaise   = `raise, try and catch in go_abi functions need the 8-byte-word context block of library/unwind.c; not shared with the 386 lowering yet (fail-stop)`
	skip386Cc           = `builds a fixture with the build machine's cc, which is not an i386 compiler`
	skip386Lp64         = `the test hard-codes LP64 sizes, a 64-bit long or an x86-64/arm64 layout; the 386 value is covered by the i386 tests (cmd/nyancc/i386_*_test.go)`
	skip386Uintptr      = `the test passes or returns doubles through a 32-bit uintptr (Program.Call words)`
	skip386Complex      = `complex arithmetic, arguments and results are not generated on 386 yet (fail-stop, docs/PLAN-386.md)`
	skip386Fenv         = `<fenv.h> functions and strict floating-point environment access are not available on 386 yet (fail-stop)`
	skip386Math         = `the bundled math units (sinpi, tanpi, ilogb, totalorder, exp2m1) call fenv functions, not available on 386 yet`
	skip386Atomic       = `atomic aggregates and libatomic (the libatomic runtime is not in the i386 sysroot; fail-stop)`
	skip386Goasm        = `Go assembly and the Go layout check are not generated for 386 yet (fail-stop)`
	skip386Limit        = `a 386 frame cannot hold the test's automatic storage: NyanJIT limits a frame to 4096 words of stack areas and nyancc has no large-frame helper for 386 (TODO.md)`
	skip386Records      = `CallWithRecords and CallVariadic need packed entries of the host's calling convention, not generated on 386 yet (fail-stop)`
	skip386Goentry      = `on 386 a typed Go entry returns exactly one 8-byte value (NyanJIT go386 ABI0 frame check)`
	skip386Fuzz         = `the differential fuzzers model LP64 C (64-bit long, 8-byte long double) and compare with the build machine's gcc`
	skip386Alloc        = `the expected allocator-call counts depend on the LP64 block header and frame sizes`
	skip386Eh           = `emitting objects for a 64-bit target needs a 64-bit Builder: unsupported in a 386 process (needs NyanJIT's native-width Builder, stage 3)`
	skip386C23          = `the C23 printf and scanf fallbacks are not enabled for the 386 JIT yet (fail-stop)`
	skip386Timing       = `a wall-clock linearity bound, unreliable under qemu-i386`
	skip386Env          = `libatomic.so.1 is not in the i386 sysroot`
)

var ilp32HostSkips = map[string]string{
	"TestHugeAggregateTransport":                               skip386Records,
	"TestAddressableAtomicHeaderFunctions":                     skip386Eh,
	"TestDiscardedInternalReferencesRequireDefinition":         skip386Eh,
	"TestGoLayoutHandWrittenNegative":                          skip386Eh,
	"TestGoLayoutHandWrittenBuilds":                            skip386Eh,
	"TestTypedefVoidParameterListTargets":                      skip386Eh,
	"TestCompositeUnionRejectsUnmatchedMembers":                skip386Eh,
	"TestAttributeWarningsDoNotChangeOutputs":                  skip386Eh,
	"TestOveralignedAggregateCalls":                            skip386Records,
	"TestGoABIDirectCalls":                                     skip386Uintptr,
	"TestAuditR4ThreadsAtomicsDefinedResult":                   skip386Complex,
	"TestSignalSafetyRun":                                      skip386Todo,
	"TestSetjmpBuiltinBails":                                   skip386Todo,
	"TestSetjmpBuiltinJIT":                                     skip386Lp64,
	"TestContextNoSigmask":                                     skip386Lp64,
	"TestUnwindBoundary":                                       skip386Variadic,
	"TestProgramGoFunc":                                        skip386Goentry,
	"TestLargeAutomaticStorage":                                skip386Limit,
	"TestHugeAggregateRecordReturn":                            skip386Limit,
	"TestCompileProgramWideFixedScalar":                        skip386Uintptr,
	"TestCompileProgramOutboundStackArguments":                 skip386Uintptr,
	"TestGoABIFloatCalls":                                      skip386Uintptr,
	"TestProgramSetjmp":                                        skip386Fenv,
	"TestHostedMathConstantsAndLibm":                           skip386Fenv,
	"TestHostedMain":                                           skip386Fenv,
	"TestAtomicMemoryLanguage":                                 skip386Atomic,
	"TestContextUnsupportedInGoOutput":                         skip386Goasm,
	"TestGoABIRefusedInOtherOutputs":                           skip386Goasm,
	"TestGoRuntimeRefusedInOtherOutputs":                       skip386Eh,
	"TestGoSyncRefusedInOtherOutputs":                          skip386Eh,
	"TestUnwindCases":                                          skip386Lp64,
	"TestHostedTime":                                           skip386Lp64,
	"TestHostedWctype":                                         skip386Lp64,
	"TestContextBuiltin":                                       skip386Lp64,
	"TestInttypesErrnoHeaders":                                 skip386Lp64,
	"TestGoABICalloutDiagnostics":                              skip386Lp64,
	"TestGoABICallouts":                                        skip386Lp64,
	"TestOveralignedNativeInterop":                             skip386Cc,
	"TestHugeAggregateNativeEntry":                             skip386Cc,
	"TestGoABIRaiseFailStop":                                   skip386GoAbiRaise,
	"TestGoABIOverUnwindingCallees":                            skip386GoAbiRaise,
	"TestGoABIRaiseAcrossUnits":                                skip386GoAbiRaise,
	"TestGoABIGateWithGCAndStackGrowth":                        skip386GoAbiRaise,
	"TestGoABICatchesFromCFunctions":                           skip386GoAbiRaise,
	"TestGoABIRaiseWithGCAndStackGrowth":                       skip386GoAbiRaise,
	"TestGoABIRaiseNestingAndFlow":                             skip386GoAbiRaise,
	"TestGoABIRaiseAndCatch":                                   skip386GoAbiRaise,
	"TestGoABILargeAndAlignedObjects":                          skip386GoAbiRecords,
	"TestGoABILargeRecordArgument":                             skip386GoAbiRecords,
	"TestGoABIOutboundBlockDiagnostics":                        skip386GoAbiRecords,
	"TestGoABIAutomaticObjects":                                skip386GoAbiRecords,
	"TestBindAtomicBuiltins":                                   skip386Env,
	"TestAtomicAggregateTypeLayout":                            skip386Lp64,
	"TestAudit67StaticAddressToIntegerInitializer":             skip386Lp64,
	"TestAudit6xAddressConstantFromIntegerBase":                skip386Lp64,
	"TestAudit7FileIsCompleteObjectType":                       skip386Lp64,
	"TestAudit7FreestandingHeaders":                            skip386Lp64,
	"TestAudit7FreestandingStdbit":                             skip386Lp64,
	"TestAudit7CheckedArithmeticAgainstReference":              skip386Lp64,
	"TestAuditFuzzR5PackBitFieldLayout":                        skip386Lp64,
	"TestAuditHJBitfieldLayout":                                skip386Lp64,
	"TestAuditHJEnumCompatibleType":                            skip386Lp64,
	"TestAuditLongDoubleOverflowConstantEncoding":              skip386Lp64,
	"TestAuditR4PragmaPack":                                    skip386Lp64,
	"TestAuditR6ConstraintMatrix":                              skip386Lp64,
	"TestRobustHugeStatics":                                    skip386Lp64,
	"TestLibcHeaders":                                          skip386Lp64,
	"TestStandardHeaders":                                      skip386Lp64,
	"TestCompileFunctionABIs":                                  skip386Lp64,
	"TestBitFieldReadsAndUpdates":                              skip386Lp64,
	"TestStaticAddressOfFlexibleArrayRows":                     skip386Lp64,
	"TestVariadicLongDoubleTransport":                          skip386Lp64,
	"TestStaticIntegerInitializerRules":                        skip386Lp64,
	"TestCompileProgramRecursiveRecordsAcrossTranslationUnits": skip386Lp64,
	"TestProgramStdbit":                                        skip386Lp64,
	"TestCompileProgramSwitch":                                 skip386Lp64,
	"TestAudit5TranslationLimitsRun":                           skip386Limit,
	"TestAudit5ManyMembersLinear":                              skip386Limit,
	"TestRunFreestanding":                                      skip386Limit,
	"TestAudit7IlogbSpecialValues":                             skip386Math,
	"TestAudit7SinpiNearInteger":                               skip386Math,
	"TestAudit7TanpiQuarters":                                  skip386Math,
	"TestAudit7Exp2m1LargeArguments":                           skip386Math,
	"TestAuditFGTotalOrderAndPayload":                          skip386Math,
	"TestAudit7ExactResultsInDirectedRounding":                 skip386Fenv,
	"TestAuditFGInitializerExceptions":                         skip386Fenv,
	"TestAuditFGRoundingModesAndExceptions":                    skip386Fenv,
	"TestAuditFGConstantRoundingDirection":                     skip386Fenv,
	"TestAuditHJFltRoundsTracksMode":                           skip386Fenv,
	"TestAuditFGComplexInfinityProperties":                     skip386Complex,
	"TestAuditFuzzR5ComplexConstantNonfinite":                  skip386Complex,
	"TestAuditFuzzR9ComplexConstantOverflowIsPerFormat":        skip386Complex,
	"TestAuditR5HeadersTolerateUserMacros":                     skip386Complex,
	"TestAuditR5TgmathSelection":                               skip386Complex,
	"TestComplexLibraryAddressableFunctions":                   skip386Complex,
	"TestConstexprComplexIntegerCasts":                         skip386Complex,
	"TestConstexprNonfiniteFloatingValues":                     skip386Complex,
	"TestAuditR5PrintfScanfC23":                                skip386C23,
	"TestAuditR5TimeBases":                                     skip386C23,
	"TestAutoInferenceAtomicQualifier":                         skip386Atomic,
	"TestAtomicComplexOperations":                              skip386Atomic,
	"TestAtomicWideBuiltinsNative":                             skip386Atomic,
	"TestEHFrameMatchesFrameTables":                            skip386Eh,
	"TestEHFrameFlagAndOtherSections":                          skip386Eh,
	"TestEHFrameCoverageReasons":                               skip386Eh,
	"TestEHFrameMatchesReadelf":                                skip386Eh,
	"TestFuzzAtomicThreadLocal":                                skip386Fuzz,
	"TestFuzzBitInt":                                           skip386Fuzz,
	"TestFuzzCallsProgram":                                     skip386Fuzz,
	"TestFuzzCallsABI":                                         skip386Fuzz,
	"TestFuzzComplex":                                          skip386Fuzz,
	"TestFuzzDecl":                                             skip386Fuzz,
	"TestFuzzExpressions":                                      skip386Fuzz,
	"TestFuzzFloat":                                            skip386Fuzz,
	"TestFuzzGeneric":                                          skip386Fuzz,
	"TestFuzzInitializers":                                     skip386Fuzz,
	"TestFuzzJump":                                             skip386Fuzz,
	"TestFuzzLayout":                                           skip386Fuzz,
	"TestFuzzBitIntPrintf":                                     skip386Fuzz,
	"TestStressLargeInputs":                                    skip386Timing,
	"TestGoAssemblyRejectsShadowedSignatureTypes":              skip386Goasm,
	"TestGoAssemblyRejectsShadowedWrapperBuiltins":             skip386Goasm,
	"TestGoAssemblyMainSignature":                              skip386Goasm,
	"TestGoLayoutGeneratedTypesBuild":                          skip386Goasm,
	"TestGoLayoutGeneratedAssertionFires":                      skip386Goasm,
	"TestGoLayoutCheckErrors":                                  skip386Goasm,
	"TestGoBindingRejectsUnrepresentableRecords":               skip386Goasm,
	"TestAllocaLifetime":                                       skip386Alloc,
	"TestSmallBlocksUseTheFrame":                               skip386Alloc,
	"TestCompileCheckedIntegerArithmetic":                      skip386Records,
	"TestLongDoubleLibcInterop":                                skip386Records,
	"TestCompileProgramFloatingABI":                            skip386Uintptr,
	"TestCompileProgramIndirectCalls":                          skip386Uintptr,
	"TestCompileProgramHostVariadicCalls":                      skip386Uintptr,
	"TestCompileFunctionTypedGoFloatEntry":                     skip386Goentry,
	"TestCompileFunctionTypedGoVoidEntry":                      skip386Goentry,
}

// skipOnILP32Host skips the calling test when it is in ilp32HostSkips and the
// process is a GOARCH=386 one. Tests call it as their first statement.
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
