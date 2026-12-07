package frontend

import (
	"testing"
)

func TestJumpParsingAST(t *testing.T) {
	f, err := parseFunctionTest(t, `int f(int n) {
   goto done; again: int x = 1; if (n) target: goto again;
   switch (n) if (n) case 2: while (n) default: break;
   done:
 }`)
	if err != nil {
		t.Fatal(err)
	}
	items := f.Statements
	want := []string{"goto", "label", "decl", "if", "switch", "label"}
	if len(items) != len(want) {
		t.Fatalf("items: %#v", items)
	}
	for i, op := range want {
		if items[i].Op != op {
			t.Fatalf("item %d: %s", i, items[i].Op)
		}
	}
	if items[0].Label != "done" || items[1].Label != "again" || items[1].ThenBranch != nil || items[5].Label != "done" || items[5].ThenBranch != nil {
		t.Fatal("incorrect block labels")
	}
	named := items[3].ThenBranch
	if named.Op != "label" || named.Label != "target" || named.ThenBranch.Op != "goto" || named.ThenBranch.Label != "again" {
		t.Fatalf("labeled statement: %#v", named)
	}
	sw := items[4].ThenBranch
	if sw.Op != "if" || sw.ThenBranch.Op != "case" || sw.ThenBranch.CaseValue != 2 || sw.ThenBranch.ThenBranch.Op != "while" || sw.ThenBranch.ThenBranch.ThenBranch.Op != "default" || sw.ThenBranch.ThenBranch.ThenBranch.ThenBranch.Op != "break" {
		t.Fatal("incorrect nested switch AST")
	}
}
