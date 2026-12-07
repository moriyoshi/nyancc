package frontend

import (
	"testing"
)

func TestVariadicCallArgumentPromotions(t *testing.T) {
	for _, src := range []string{
		`int v(int, ...); int f(float x, unsigned char c, int a[2]) { return v(1, x, c, "x", f, 2L, 3.0); }`,
		`int f(int (*v)(int, ...), float x, unsigned char c, int a[2]) { return v(1, x, c, "x", f, 2L, 3.0); }`,
	} {
		u, err := parseUnitTest(t, src)
		if err != nil {
			t.Errorf("%s: %v", src, err)
			continue
		}
		call := u.Declarations[len(u.Declarations)-1].Definition.Body
		if len(call.Arguments) != 7 {
			t.Fatalf("got %d arguments", len(call.Arguments))
		}
		for _, tc := range []struct {
			index int
			op    string
			typ   CType
		}{
			{1, "cast", TargetDouble}, {2, "cast", TargetIntType},
			{3, "decay", PointerTo(TargetPlainChar(HostTarget()))}, {4, "funcaddr", PointerTo(DeclarationFunctionType(u.Declarations[len(u.Declarations)-1]))},
			{5, "literal", TargetLong}, {6, "float", TargetDouble},
		} {
			arg := call.Arguments[tc.index]
			if arg.Op != tc.op || !CompatibleCType(arg.Typ, tc.typ) {
				t.Errorf("argument %d: op %s type %s, want %s %s", tc.index, arg.Op, arg.Typ.Name, tc.op, tc.typ.Name)
			}
		}
	}
}
