package frontend

import "testing"

func TestVaDiagnostics(t *testing.T) {
	for _, source := range []string{
		`typedef __nyancc_va_list va_list; int f(void) { va_list a; __nyancc_va_start(a); return 0; }`,
		`int f(...) { int a; __nyancc_va_start(a); return 0; }`,
		`typedef __nyancc_va_list va_list; struct X; int f(...) { va_list a; __nyancc_va_arg(a, struct X); return 0; }`,
		`typedef __nyancc_va_list va_list; int f(...) { va_list a; __nyancc_va_arg(a, int [2]); return 0; }`,
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %q", source)
		}
	}
	tokens, err := LexSource("typedef __nyancc_va_list va_list;\n")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseIntTranslationUnitForTarget(tokens, TargetFor("unknown")); err == nil {
		t.Fatal("accepted unsupported target")
	}
}

func TestVaArgRecordTypes(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		for _, kind := range []string{"struct", "union"} {
			source := `typedef __nyancc_va_list va_list; ` + kind + ` S { int x; }; ` + kind + ` S f(...) { va_list a; return __nyancc_va_arg(a, const ` + kind + ` S); }`
			tokens, err := LexSource(source + "\n")
			if err != nil {
				t.Fatal(err)
			}
			u, err := ParseIntTranslationUnitForTarget(tokens, TargetFor(arch))
			if err != nil {
				t.Fatalf("%s %s: %v", arch, kind, err)
			}
			e := u.Declarations[0].Definition.Statements[1].Expr
			if e.Op != "va_arg" || !e.Typ.IsRecord() || e.Typ.Qualifiers() != 0 || !e.Left.Typ.IsPointer() {
				t.Fatalf("%s %s: unexpected va_arg: %#v", arch, kind, e)
			}
		}
	}
}

func TestVaArgRecordsCollectedPerFunction(t *testing.T) {
	source := `typedef __nyancc_va_list va_list;
struct S { int x; }; union U { int x; double d; };
int helper(va_list ap) {
    struct S s = __nyancc_va_arg(ap, struct S);
    s = __nyancc_va_arg(ap, const struct S);
    return s.x;
}
int next(va_list ap) { union U u = __nyancc_va_arg(ap, union U); return u.x; }
int plain(void) { return 0; }
`
	for _, arch := range []string{"amd64", "arm64"} {
		tokens, err := LexSource(source)
		if err != nil {
			t.Fatal(err)
		}
		u, err := ParseIntTranslationUnitForTarget(tokens, TargetFor(arch))
		if err != nil {
			t.Fatalf("%s: %v", arch, err)
		}
		for i, want := range []string{"S", "U", ""} {
			records := u.Declarations[i].Definition.VaArgRecords
			if want == "" {
				if len(records) != 0 {
					t.Errorf("%s: records leaked into plain function", arch)
				}
			} else if len(records) != 1 || records[0].Tag != want {
				t.Errorf("%s: function %d records = %v, want %s", arch, i, records, want)
			}
		}
	}
}
