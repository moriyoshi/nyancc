package frontend

import "testing"

func TestForAndDoParsing(t *testing.T) {
	f, err := parseFunctionTest(t, `int f(int n) {
		for (int i = 0; i < n; i = i + 1) { if (i) continue; }
		do { n = n - 1; if (n) break; } while (n);
		for (;;) break;
		return n;
	}`)
	if err != nil {
		t.Fatal(err)
	}
	first, second, third := f.Statements[0], f.Statements[1], f.Statements[2]
	if first.Op != "for" || len(first.Statements) != 1 || first.Statements[0].Op != "decl" || first.Expr == nil || first.Update == nil || first.ThenBranch == nil {
		t.Fatalf("for: %#v", first)
	}
	if second.Op != "do" || second.Expr == nil || second.ThenBranch == nil {
		t.Fatalf("do: %#v", second)
	}
	if third.Op != "for" || len(third.Statements) != 0 || third.Expr != nil || third.Update != nil {
		t.Fatalf("empty for: %#v", third)
	}
	if _, err := parseFunctionTest(t, `int f(int n) { for (n = 0; n < 2; n = n + 1) ; return n; }`); err != nil {
		t.Fatal(err)
	}
}
