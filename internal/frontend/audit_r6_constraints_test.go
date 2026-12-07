package frontend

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

type probe struct {
	src string
	dev string // non-empty: documented deviation, with the reason
}
