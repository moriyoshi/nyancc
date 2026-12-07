package frontend

import "testing"

func TestRecordMemberExpressions(t *testing.T) {
	for _, tt := range []struct {
		source, base string
		offset       int
	}{
		{`struct S { char a; int b; }; int f(struct S *p) { return p->b; }`, "deref", 4},
		{`union U { char a; int b; }; int f(union U *p) { return (*p).b; }`, "deref", 0},
	} {
		f, err := parseFunctionTest(t, tt.source)
		if err != nil {
			t.Errorf("%s: %v", tt.source, err)
			continue
		}
		e := f.Body
		if e.Op != "member" || e.Left.Op != tt.base || e.Member.Name != "b" || e.Member.Offset != tt.offset || !CompatibleCType(e.Typ, TargetIntType) {
			t.Errorf("%s: unexpected member expression %#v", tt.source, e)
		}
	}
}
