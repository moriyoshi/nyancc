package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestControlStatementBlockScopes(t *testing.T) {
	requireJITHost(t)
	const source = `
static int choice(int take) {
    int value;
    if (sizeof(enum { condition = 3 }) && take)
        value = condition + (sizeof(enum { branch = 5 }) ? branch : 0);
    else
        value = condition + (sizeof(enum { branch = 7 }) ? branch : 0);
    enum { condition = 11, branch = 13 };
    return value + condition + branch;
}

static int loops(void) {
    int i = 0, total = 0;
    while (sizeof(enum { control = 3 }) && i++ < 1)
        total += control + (sizeof(enum { side = 5 }) ? side : 0);
    enum { control = 7, side = 11 };
    total += control + side;

    do total += sizeof(enum { tail = 3 }) ? tail : 0;
    while (sizeof(enum { tail = 5 }) && 0);
    enum { tail = 13 };
    total += tail;

    for (int j = sizeof(enum { first = 1 }) ? 0 : 1; j < 1; ++j)
        total += sizeof(enum { first = 6 }) ? first : 0;
    enum { first = 11 };
    total += first;

    switch (sizeof(enum { selected = 5 }) ? selected : 0) {
    case selected: total += selected; break;
    }
    enum { selected = 7 };
    return total + selected;
}

static int tags(void) {
    struct Value { char x; };
    if (sizeof(struct Value { long x; }) == sizeof(long)) {
        if (sizeof(struct Value) != sizeof(long)) return 0;
    }
    return sizeof(struct Value) == sizeof(char);
}

int entry(void) {
    return choice(0) == 34 && choice(1) == 32 && loops() == 71 && tags() ? 42 : 0;
}
`
	for _, convention := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, convention)
		if err != nil {
			t.Fatalf("%v: %v", convention, err)
		}
		assertProgramResult(t, p, "entry", 42)
		p.Close()
	}
}

func TestControlBlockIdentifierDoesNotEscape(t *testing.T) {
	for _, source := range []string{
		`int f(void) { if (sizeof(enum { hidden = 1 })) ; return hidden; }`,
		`int f(void) { if (1) (void)sizeof(enum { hidden = 1 }); else return hidden; return 0; }`,
		`int f(void) { do (void)sizeof(enum { hidden = 1 }); while (hidden); return 0; }`,
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted escaped identifier in %q", source)
		}
	}
}
