package nyancc

import "testing"

func TestRecordExpressionConstraints(t *testing.T) {
	for _, source := range []string{
		`struct S { int x; }; int f(struct S *p) { return p->missing; }`,
		`struct S { int x; }; int f(struct S *p) { return p.x; }`,
		`int f(int *p) { return p->x; }`,
		`struct S; int f(struct S *p) { return (p + 1) != 0; }`,
		`struct S; long f(struct S *p, struct S *q) { return p - q; }`,
		`struct S; int f(struct S *p, struct S *q) { *p = *q; return 0; }`,
		`struct S { int x; }; struct T { int x; }; int f(struct S *p, struct T *q) { *p = *q; return 0; }`,
	} {
		if _, err := parseFunctionTest(t, source); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
	for _, source := range []string{
		`struct S; struct S *f(struct S *p) { return &*p; }`,
		`struct S { int x; }; int f(struct S *p, struct S *q) { *p = *q; return p->x; }`,
		`struct S { int x; }; unsigned long f(void) { return sizeof(struct S); }`,
	} {
		if _, err := parseFunctionTest(t, source); err != nil {
			t.Errorf("%s: %v", source, err)
		}
	}
}
