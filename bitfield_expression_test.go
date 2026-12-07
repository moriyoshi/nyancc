package nyancc

import "testing"

func TestBitFieldOperandConstraints(t *testing.T) {
	for _, expr := range []string{"&p->n", "sizeof p->n", "sizeof(p->n)", "sizeof(typeof(p->n))", "__nyancc_offsetof(struct S, n)"} {
		src := "struct S { unsigned int n:3; }; unsigned long f(struct S *p) { return " + expr + "; }"
		if _, err := parseFunctionTest(t, src); err == nil {
			t.Errorf("accepted %s", expr)
		}
	}
	for _, expr := range []string{"sizeof(+p->n)", "sizeof(typeof(+p->n))", "p->n + 1"} {
		src := "struct S { unsigned int n:3; }; unsigned long f(struct S *p) { return " + expr + "; }"
		if _, err := parseFunctionTest(t, src); err != nil {
			t.Errorf("%s: %v", expr, err)
		}
	}
}
