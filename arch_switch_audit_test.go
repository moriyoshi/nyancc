package nyancc

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"sort"
	"strings"
	"testing"
)

// The code generator was written for two architectures, and many choices read
// `if arch == "amd64" { ... } else { arm64 }`: a third architecture would take
// the else branch without a diagnostic. TestArchitectureChoices lists every
// such two-way choice in the root package. Each one is either guarded (the
// 386 lowering cannot reach it: the function says why in the table below) or
// has an explicit 386 arm. A new two-way choice fails the test until it is
// triaged here.
//
// The key is the file and enclosing function. The value says why 386 does not
// reach it or where it is rejected. (An `if` on the architecture with no else
// counts too: the code after it is the other architecture's.)
var archChoiceTriage = map[string]string{
	"abi_records.go classifyRecord":                       "register classification of records; 386 passes records on the stack (lower_cdecl32.go) and never plans them",
	"abi_records.go planCall":                             "register-based plans: lowerIntFunctionBody and callExpression take the 386 path first (needsAdapter386 covers every case planCall served)",
	"abi_records.go recordArgument":                       "register classification (see planCall)",
	"eh_frame_stubs.go objectFrameCallFrame":              "the frame-storage trampoline (objectFrameCall) is amd64 and arm64 only: 386 has no frame-storage entry and gets no table from it",
	"fenv_library.go isFenvDeclaration":                   "the fenv library is gated to amd64 and arm64; 386 calls an external fegetround and the like",
	"lower_flt_rounds.go fltRoundsTemplate":               "the FLT_ROUNDS reader is amd64 and arm64 only (it returns an error for 386); the amd64 arm only adds the table of its stack use",
	"go_assembly.go emitGoAssemblyPackage":                "Go assembly output is rejected for 386 (newIntTarget)",
	"go_assembly.go goAssemblyWorkspace":                  "Go assembly output is rejected for 386 (newIntTarget)",
	"go_assembly.go writeGoAssemblyBody":                  "Go assembly output is rejected for 386 (newIntTarget)",
	"go_assembly.go writeGoAssemblyBytes":                 "Go assembly output is rejected for 386 (newIntTarget)",
	"go_assembly.go writeGoAssemblyCode":                  "Go assembly output is rejected for 386 (newIntTarget)",
	"go_assembly_foreign.go writeGoAssemblyAddress":       "Go assembly output is rejected for 386 (newIntTarget)",
	"go_assembly_signature.go goAssemblySignature":        "Go assembly output is rejected for 386 (newIntTarget)",
	"go_assembly_tls.go writeGoAssemblyTLSState":          "Go assembly output is rejected for 386 (newIntTarget)",
	"go_layout_check.go EmitGoLayoutCheck":                "Go layout output is rejected for 386 (newIntTarget)",
	"go_native_variadic.go writeGoPackedVariadicHelpers":  "Go output is rejected for 386 (newIntTarget)",
	"go_native_variadic.go writeGoVariadicRecordCase":     "Go output is rejected for 386 (newIntTarget)",
	"lower_complex.go projectComplex":                     "complex values are rejected on 386 (reject386Types)",
	"lower_complex_extended.go multiplyLongDoubleComplex": "complex long double is rejected on 386 (reject386Types)",
	"lower_fenv.go beginFenvRound":                        "records reject386: rounding pragmas are not supported on 386",
	"lower_long_double.go compareLongDouble":              "x87 format on amd64 and 386: the 386 arm is the same test (lower_long_double386.go loads the 12-byte value)",
	"lower_long_double.go longDoubleIsNaN":                "x87 format on amd64 and 386: the same test",
	"lower_outbound.go callWithOutboundPlan":              "the register adapters are not used on 386: callExpression branches to call386 first",
	"lower_outbound.go usesLargeAMD64Stack":               "returns false unless amd64",
	"lower_va.go vaStart":                                 "the register save area of amd64 and arm64: 386 uses variadic386 (variadicExpression branches first)",
	"lower_va_record.go vaRecordArg":                      "register save areas: 386 uses variadic386 (variadicExpression branches first)",
	"lower_va_record.go vaRecordFromStack":                "register save areas: 386 uses variadic386 (variadicExpression branches first)",
	"object_freestanding.go freestandingTLSUnit":          "TLS variant II (amd64 and 386) or variant I (arm64): both arms are explicit",
	"standard_library.go appendStandardLibraryC23":        "hosted libraries: hosted 386 translation is rejected (emitObjectUnits)",
	"standard_library.go standardLibraryDefinitions":      "hosted libraries: hosted 386 translation is rejected (emitObjectUnits)",
	"syso_aggregate.go aggregateType":                     ".syso output is rejected for 386 (newIntTarget)",
	"threads_library.go isThreadsDeclaration":             "the threads library is gated to amd64 and arm64",
	"tls_runtime_linux.go tlsThreadFDsAvailable":          "thread pidfd tracking is amd64 and arm64 only; 386 has no tracking",
}

func TestArchitectureChoices(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			fname := fn.Name.Name
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.IfStmt:
					if archComparison(n.Cond) {
						found[name+" "+fname] = true
					}
				case *ast.SwitchStmt:
					amd, arm, has386, hasDefault := false, false, false, false
					for _, c := range n.Body.List {
						cc := c.(*ast.CaseClause)
						if cc.List == nil {
							hasDefault = true
						}
						for _, e := range cc.List {
							if lit, ok := e.(*ast.BasicLit); ok {
								switch strings.Trim(lit.Value, `"`) {
								case "amd64":
									amd = true
								case "arm64":
									arm = true
								case "386":
									has386 = true
								}
							}
						}
					}
					if (amd || arm) && !has386 {
						// A switch with an error default is an explicit choice.
						if !hasDefault || !defaultReturnsError(n) {
							found[name+" "+fname] = true
						}
					}
				}
				return true
			})
		}
	}
	var missing []string
	for key := range found {
		if _, ok := archChoiceTriage[key]; !ok {
			missing = append(missing, key)
		}
	}
	for key := range archChoiceTriage {
		if !found[key] {
			t.Errorf("archChoiceTriage entry %q matches no two-way choice any more: remove it", key)
		}
	}
	sort.Strings(missing)
	for _, key := range missing {
		t.Errorf("two-way architecture choice %q is not triaged for 386 (add a 386 arm, or explain in archChoiceTriage why 386 cannot reach it)", key)
	}
}

// archComparison reports an == or != comparison of an architecture value
// with "amd64" or "arm64".
func archComparison(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.BinaryExpr:
		if e.Op == token.EQL || e.Op == token.NEQ {
			for _, side := range []ast.Expr{e.X, e.Y} {
				if lit, ok := side.(*ast.BasicLit); ok && (lit.Value == `"amd64"` || lit.Value == `"arm64"`) {
					return true
				}
			}
		}
		return archComparison(e.X) || archComparison(e.Y)
	case *ast.ParenExpr:
		return archComparison(e.X)
	}
	return false
}

func defaultReturnsError(s *ast.SwitchStmt) bool {
	for _, c := range s.Body.List {
		cc := c.(*ast.CaseClause)
		if cc.List != nil {
			continue
		}
		for _, stmt := range cc.Body {
			if _, ok := stmt.(*ast.ReturnStmt); ok {
				return true
			}
		}
	}
	return false
}
