package nyancc

// Mechanical constraint audit (round 6). Every "Constraints" paragraph of
// N3220 clause 6 (and the diagnosable "shall" requirements of clause 7) is a
// row of a table with at least one violating probe and one near-miss valid
// probe; clause 6 Syntax productions are rows of a second table. The test runs
// every probe and reports rows that are uncovered or whose probes misbehave.
//
// A bad probe must produce an error that carries "m.c:LINE:COL:" and is not a
// panic or internal error. A good probe must compile and f() must return 1.
// A probe with a non-empty dev field is a documented deviation: it records the
// opposite behaviour (a bad probe is accepted, or a good one is rejected) with
// the reason, and the test fails if the behaviour changes without the table
// being updated.
//
// NYANCC_MATRIX_WRITE=1 regenerates docs/constraint-matrix.md.

import (
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

type probe struct {
	src string
	dev string // non-empty: documented deviation, with the reason
}

type constraintRow struct {
	clause string
	para   int
	req    string
	bad    []probe
	good   []probe
}

type syntaxRow struct {
	prod    string // production or lexical element
	clause  string
	valid   []probe
	invalid []probe
}

// matrixFS is the include root of the probes: a few fixed files over the
// standard headers.
type matrixFS struct{ files fstest.MapFS }

func (m matrixFS) Open(name string) (fs.File, error) {
	if f, err := m.files.Open(name); err == nil {
		return f, nil
	}
	return StandardHeaders().Open(name)
}

var matrixInclude = matrixFS{fstest.MapFS{
	"inc.h":    {Data: []byte("#define INC_H 1\n")},
	"data.bin": {Data: []byte{1, 2, 3, 4}},
	"empty":    {},
}}

type probeResult struct {
	ok   bool   // behaved as the table expects
	err  string // compile error, or ""
	why  string // why not ok
	diag string // the diagnostic of a rejected probe
}

var diagLocation = regexp.MustCompile(`m\.c:\d+:\d+:`)

// runProbe compiles src; wantReject says the table expects a diagnostic. For an
// accepted program it runs f and reports its result.
func runProbe(src string, wantReject bool) (res probeResult) {
	defer func() {
		if r := recover(); r != nil {
			res = probeResult{why: fmt.Sprintf("PANIC: %v", r)}
		}
	}()
	if !strings.HasSuffix(src, "\n") {
		src += "\n"
	}
	unit := TranslationUnit{Source: src, Options: SourceOptions{Name: "m.c", Hosted: true, IncludeFS: matrixInclude, Warning: func(string) {}}}
	prog, err := CompileProgram([]TranslationUnit{unit}, compile.TargetSpec{}, abi.C)
	if err != nil {
		res.diag = err.Error()
		res.err = err.Error()
		low := strings.ToLower(res.err)
		switch {
		case strings.Contains(low, "panic") || strings.Contains(low, "internal error") || strings.Contains(low, "runtime error") || strings.Contains(low, "nil pointer") || strings.Contains(low, "goroutine"):
			res.why = "internal error text in diagnostic: " + res.err
		case !wantReject:
			res.why = "rejected: " + res.err
		case wantReject && strings.Contains(low, "undefined function") && !strings.Contains(low, "internal linkage"):
			res.why = "rejected only because a function is undefined: " + res.err
		case !diagLocation.MatchString(res.err):
			res.why = "diagnostic lacks file:line:col: " + res.err
		default:
			res.ok = true
		}
		return res
	}
	defer prog.Close()
	if wantReject {
		res.why = "accepted"
		return res
	}
	got, err := prog.Call("f")
	if err != nil {
		res.why = "call: " + err.Error()
		return res
	}
	if int32(got) != 1 {
		res.why = fmt.Sprintf("f() returned %d, want 1", int32(got))
		return res
	}
	res.ok = true
	return res
}

// required lists the Constraints paragraphs of N3220 clause 6 as "clause:para"
// (extracted mechanically from the text, examples excluded).
var requiredConstraints = strings.Fields(`
6.4:2 6.4.3:2 6.4.4.1:2 6.4.4.3:2 6.4.4.5:9 6.4.4.5:10 6.4.5:2 6.5.2:2 6.5.2.1:2 6.5.3.2:1 6.5.3.3:1 6.5.3.3:2
6.5.3.4:1 6.5.3.4:2 6.5.3.5:1 6.5.3.6:2 6.5.3.6:3 6.5.3.6:4 6.5.4.1:1 6.5.4.2:1 6.5.4.2:2 6.5.4.3:1 6.5.4.4:1
6.5.5:2 6.5.5:3 6.5.5:4 6.5.6:2 6.5.6:3 6.5.7:2 6.5.7:3 6.5.7:4 6.5.8:2 6.5.9:2 6.5.9:3 6.5.10:2 6.5.10:3
6.5.11:2 6.5.12:2 6.5.13:2 6.5.14:2 6.5.15:2 6.5.16:2 6.5.16:3 6.5.16:4 6.5.17.1:2 6.5.17.2:1 6.5.17.3:1
6.5.17.3:2 6.5.17.3:3 6.6:3 6.6:4 6.7.1:2 6.7.1:4 6.7.1:5 6.7.2:2 6.7.2:3 6.7.2:4 6.7.2:5 6.7.2:6 6.7.3.1:2 6.7.3.1:3
6.7.3.1:4 6.7.3.2:2 6.7.3.2:3 6.7.3.2:4 6.7.3.2:5 6.7.3.2:6 6.7.3.3:3 6.7.3.3:4 6.7.3.3:5 6.7.3.3:6 6.7.3.3:7
6.7.3.3:8 6.7.3.4:1 6.7.3.4:2 6.7.3.4:3 6.7.3.5:2 6.7.3.5:3 6.7.3.6:3 6.7.4.1:2 6.7.4.1:3 6.7.4.1:4 6.7.5:2
6.7.5:3 6.7.5:4 6.7.6:2 6.7.6:3 6.7.6:4 6.7.6:5 6.7.7.3:1 6.7.7.3:2 6.7.7.4:1 6.7.7.4:2 6.7.7.4:3 6.7.9:2
6.7.10:1 6.7.11:3 6.7.11:4 6.7.11:5 6.7.11:6 6.7.11:7 6.7.11:8 6.7.12:2 6.7.13.2:2 6.7.13.3:1 6.7.13.4:1
6.7.13.5:1 6.7.13.5:2 6.7.13.6:1 6.7.13.7:2 6.7.13.8.1:1 6.7.13.8.1:2 6.8.2:2 6.8.2:3 6.8.5.2:1 6.8.5.3:1
6.8.5.3:2 6.8.5.3:3 6.8.6.1:2 6.8.7.2:1 6.8.7.3:1 6.8.7.4:1 6.8.7.5:1 6.9.1:2 6.9.1:3 6.9.2:2 6.9.2:3 6.9.2:4
6.9.2:5 6.9.2:6 6.9.3:3 6.10.1:8 6.10.1:9 6.10.2:3 6.10.2:4 6.10.2:5 6.10.2:6 6.10.2:7 6.10.2:9 6.10.2:10 6.10.3:1
6.10.4.1:3 6.10.4.1:4 6.10.4.1:5 6.10.4.1:6 6.10.4.2:1 6.10.4.2:2 6.10.4.3:1 6.10.4.4:1 6.10.4.5:1 6.10.5:1
6.10.5:2 6.10.5:3 6.10.5:4 6.10.5:5 6.10.5:6 6.10.5.1:3 6.10.5.2:1 6.10.5.3:1 6.10.6:1 7.2:2 7.16.1:1 7.17:1 7.18:1 7.20:3 7.21.2:3`)

// noValidProbe lists rows whose requirement only concerns a feature nyancc does
// not provide, so no valid program exists to run.
var noValidProbe = map[string]bool{"6.5.6:3": true, "6.5.7:4": true, "6.5.9:3": true, "6.5.10:3": true, "6.5.16:4": true, "6.5.17.3:3": true}

// noViolation lists rows that restrict a feature nyancc supports, so no program
// violates them: __STDC_NO_ATOMICS__ is 0.
var noViolation = map[string]bool{"6.7.3.5:2": true, "6.7.4.1:3": true}

func allConstraintRows() []constraintRow {
	var rows []constraintRow
	rows = append(rows, constraintRowsExpr...)
	rows = append(rows, constraintRowsDecl...)
	rows = append(rows, constraintRowsStmt...)
	rows = append(rows, constraintRowsPP...)
	rows = append(rows, constraintRowsLib...)
	rows = append(rows, constraintRowsUnwind...)
	return rows
}

type outcome struct {
	row     string
	kind    string // bad, good, invalid, valid
	src     string
	res     probeResult
	dev     string
	fixedBy string
}

// runAll runs every probe concurrently and returns the outcomes in table order.
func runAll() (outs []outcome) {
	type job struct {
		row, kind string
		p         probe
		reject    bool
	}
	var jobs []job
	for _, r := range allConstraintRows() {
		id := fmt.Sprintf("%s p%d", r.clause, r.para)
		for _, p := range r.bad {
			jobs = append(jobs, job{id, "bad", p, true})
		}
		for _, p := range r.good {
			jobs = append(jobs, job{id, "good", p, false})
		}
	}
	for _, r := range syntaxRows {
		id := "syntax " + r.prod
		for _, p := range r.invalid {
			jobs = append(jobs, job{id, "invalid", p, true})
		}
		for _, p := range r.valid {
			jobs = append(jobs, job{id, "valid", p, false})
		}
	}
	outs = make([]outcome, len(jobs))
	var wg sync.WaitGroup
	par := 8
	if os.Getenv("NYANCC_MATRIX_TRACE") != "" {
		par = 1
	}
	sem := make(chan struct{}, par)
	for i, j := range jobs {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			// A documented deviation expects the opposite of the nominal outcome.
			if par == 1 {
				fmt.Fprintf(os.Stderr, "PROBE %s %s: %q\n", j.row, j.kind, j.p.src)
			}
			res := runProbe(j.p.src, j.reject != (j.p.dev != ""))
			outs[i] = outcome{row: j.row, kind: j.kind, src: j.p.src, res: res, dev: j.p.dev}
		}()
	}
	wg.Wait()
	return outs
}

func TestAuditR6ConstraintMatrix(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	rows := allConstraintRows()

	// Coverage of the extracted constraint paragraphs.
	have := map[string]*constraintRow{}
	for i := range rows {
		have[fmt.Sprintf("%s:%d", rows[i].clause, rows[i].para)] = &rows[i]
	}
	var uncovered []string
	for _, id := range requiredConstraints {
		r := have[id]
		switch {
		case r == nil:
			uncovered = append(uncovered, id+" (no row)")
		case len(r.bad) == 0 && !noViolation[id]:
			uncovered = append(uncovered, id+" (no violating probe)")
		case len(r.good) == 0 && !noValidProbe[id]:
			uncovered = append(uncovered, id+" (no valid probe)")
		}
	}
	for _, id := range uncovered {
		t.Errorf("uncovered: %s", id)
	}
	for _, r := range syntaxRows {
		if len(r.valid) == 0 || len(r.invalid) == 0 {
			t.Errorf("syntax row %s lacks a valid or an invalid sentence", r.prod)
		}
	}

	outs := runAll()
	var bad []string
	for _, o := range outs {
		if o.res.ok {
			continue
		}
		reason := o.res.why
		if o.dev != "" {
			reason = "deviation no longer holds (" + o.dev + "): " + reason
		}
		bad = append(bad, fmt.Sprintf("[%s %s] %s\n    %s", o.row, o.kind, reason, strings.ReplaceAll(strings.TrimSpace(o.src), "\n", "\n    ")))
	}
	sort.Strings(bad)
	for _, b := range bad {
		t.Error(b)
	}
	probes, rowsN := 0, 0
	for _, r := range rows {
		rowsN++
		probes += len(r.bad) + len(r.good)
	}
	for _, r := range syntaxRows {
		rowsN++
		probes += len(r.valid) + len(r.invalid)
	}
	t.Logf("%d rows (%d constraint paragraphs required, %d uncovered), %d probes, %d failing", rowsN, len(requiredConstraints), len(uncovered), probes, len(bad))

	if dump := os.Getenv("NYANCC_MATRIX_DUMP"); dump != "" {
		var sb strings.Builder
		for _, o := range outs {
			if o.res.diag != "" {
				fmt.Fprintf(&sb, "%s\t%s\t%s\t%s\n", o.row, o.kind, strings.ReplaceAll(strings.TrimSpace(o.src), "\n", " ⏎ "), o.res.diag)
			}
		}
		os.WriteFile(dump, []byte(sb.String()), 0o644)
	}
	if os.Getenv("NYANCC_MATRIX_WRITE") != "" {
		writeMatrixDoc(outs)
	}
}

// writeMatrixDoc regenerates docs/constraint-matrix.md.
func writeMatrixDoc(outs []outcome) {
	var sb strings.Builder
	sb.WriteString("# N3220 constraint matrix\n\nGenerated by `NYANCC_MATRIX_WRITE=1 go test -run TestAuditR6ConstraintMatrix`. Rows live in `audit_r6_constraints_*_test.go`.\nEach constraint paragraph has violating probes (must give a located diagnostic) and near-miss valid probes (must compile and return 1). `dev` marks a documented deviation.\n\n")
	sb.WriteString("| Clause | Para | Requirement | Violating | Valid | Deviations |\n|---|---|---|---|---|---|\n")
	for _, r := range allConstraintRows() {
		var devs []string
		for _, p := range append(append([]probe{}, r.bad...), r.good...) {
			if p.dev != "" {
				devs = append(devs, p.dev)
			}
		}
		note := strings.Join(devs, "; ")
		if noViolation[fmt.Sprintf("%s:%d", r.clause, r.para)] {
			note = strings.TrimSpace("no violating probe possible: the feature (atomics) is supported. " + note)
		}
		if noValidProbe[fmt.Sprintf("%s:%d", r.clause, r.para)] {
			note = strings.TrimSpace("no valid probe possible: decimal floating types are unsupported (diagnosed as required by 6.7.3.1p3). " + note)
		}
		fmt.Fprintf(&sb, "| %s | %d | %s | %d | %d | %s |\n", r.clause, r.para, r.req, len(r.bad), len(r.good), strings.ReplaceAll(note, "|", "/"))
	}
	sb.WriteString("\n## Syntax productions\n\n| Clause | Production | Valid | Invalid | Deviations |\n|---|---|---|---|---|\n")
	for _, r := range syntaxRows {
		var devs []string
		for _, p := range append(append([]probe{}, r.valid...), r.invalid...) {
			if p.dev != "" {
				devs = append(devs, p.dev)
			}
		}
		fmt.Fprintf(&sb, "| %s | %s | %d | %d | %s |\n", r.clause, strings.ReplaceAll(r.prod, "|", "/"), len(r.valid), len(r.invalid), strings.ReplaceAll(strings.Join(devs, "; "), "|", "/"))
	}
	sb.WriteString(matrixReadings)
	os.WriteFile("docs/constraint-matrix.md", []byte(sb.String()), 0o644)
}

// matrixReadings is the fixed commentary appended to the generated matrix.
const matrixReadings = `
## Readings chosen where N3220 differs from C17 or is ambiguous

- 6.9.3p1: a file-scope ` + "`thread_local`" + ` declaration is an external definition, not a tentative one (C17 allowed repeated ` + "`_Thread_local int a;`" + `), so two of them are a duplicate definition.
- 6.9.3p3: a tentative definition with internal linkage must have complete type at that point (` + "`static int a[]; static int a[2];`" + ` is rejected).
- 6.7.6p2: ` + "`alignas`" + ` is not forbidden on a function parameter any more (C17 listed parameters); accepted.
- 6.7.13.2p2: an unprefixed attribute identifier outside the standard list is a constraint violation; a prefixed unknown attribute is ignored.
- 6.7.13.8.1p2 with footnote 176: ` + "`unsequenced`/`reproducible`" + ` go right after the parameter list; a leading ` + "`[[unsequenced]]`" + ` is rejected.
- 6.7.13.6p1: ` + "`[[fallthrough]]`" + ` at the end of a nested block before a case label is accepted (gcc rejects); the text is silent on a block that ends.
- 6.8.2: a label may be followed by a declaration (C23); ` + "`{ l: }`" + ` is valid.
- 6.7.10: ` + "`auto x = f;`, `auto (x) = 1;`, `auto x = a, y = 1.5;`" + ` are accepted (6.7.10p2 only constrains the form of each init-declarator).
- 6.7.2p6: a ` + "`constexpr`" + ` object of integer type (including ` + "`_Bool`" + `) needs an integer constant expression: ` + "`constexpr int i = 2.0;`" + ` and ` + "`constexpr _Bool b = nullptr;`" + ` are rejected.
- 6.6p8: a function call is not an allowed operand of an integer constant expression even in the unevaluated arm of ` + "`?:`" + `.
- 7.x: ` + "`isless`" + ` and the other comparison macros are functions, so complex or integer arguments convert instead of being diagnosed; ` + "`INTn_C`" + ` does not check its argument.

## nyancc extension rows

The rows whose clause starts with ` + "`nyancc`" + ` are not N3220 constraints. They cover the extensions of ` + "`docs/DESIGN-unwind.md`" + ` (clean-up attribute on locals and parameters, ` + "`nyancc::scope`" + `, ` + "`nyancc::defer`" + `, the GNU ` + "`__attribute__`" + ` syntax and ` + "`__has_attribute`" + `); the behaviour is described in ` + "`docs/IMPLEMENTATION_DEFINED.md`" + ` (J.5). A violating probe must produce a located diagnostic, a valid probe must run and return 1.
`
