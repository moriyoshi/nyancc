package nyancc

import (
	"fmt"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileProgramGoto(t *testing.T) {
	requireJITHost(t)
	const source = `
int backward(int n) {
    int result = 39;
again:
    if (n-- > 0) {
        result++;
        goto again;
    }
    return result;
}
int enter_loop(void) {
    int i = 0, n = 0;
    goto inside;
    for (i = 7; i < 2; ++i) {
        n += 10;
inside:
        n += 16;
    }
    return n;
}
int enter_branch(void) {
    int n = 0;
    goto other;
    if (++n) {
        n += 100;
    } else {
        n += 1000;
other:
        n += 40;
    }
    return n + 2;
}
int enter_switch_prefix(void) {
    int n = 40;
    goto prefix;
    switch (++n) {
prefix:
        n++;
    case 1:
        return n + 1;
    default:
        return 0;
    }
    return 0;
}
int labeled_declaration(void) {
    goto init;
init:
    int n = 42;
    return n;
trailing:
}
`
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "backward", 42, 3)
			for _, name := range []string{"enter_loop", "enter_branch", "enter_switch_prefix", "labeled_declaration"} {
				assertProgramResult(t, p, name, 42)
			}
		})
	}
}

func TestCompileProgramNestedCaseLabels(t *testing.T) {
	requireJITHost(t)
	const source = `
int case_in_if(int x) {
    int n = 40;
    switch (x) {
    default:
        n += 3;
        if (++n) {
            n += 5;
        case 2:
            n += 2;
        } else {
            n += 100;
        }
    }
    return n;
}
int case_in_loop(int x) {
    int n = 0;
    switch (x)
        do {
            n += 100;
        case 5:
            n += 21;
        } while (n < 40);
    return n;
}
int nearest_switch(int x) {
    int n = 0;
    switch (x) {
    case 1:
        switch (2) {
        case 2:
            n = 40;
            break;
        default:
            n = 7;
        }
        n += 2;
        break;
    case 2:
        n = 12;
        break;
    }
    return n;
}
int single_case(int x) {
    switch (x) case 3: return 42;
    return 17;
}
int continue_loop(void) {
    int n = 40;
    for (int i = 0; i < 3; i++) {
        switch (i) {
        case 1: continue;
        default: break;
        }
        n++;
    }
    return n;
}
`
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "case_in_if", 42, 2)
			assertProgramResult(t, p, "case_in_if", 51, 0)
			assertProgramResult(t, p, "case_in_loop", 142, 5)
			assertProgramResult(t, p, "case_in_loop", 0, 6)
			assertProgramResult(t, p, "nearest_switch", 42, 1)
			assertProgramResult(t, p, "nearest_switch", 12, 2)
			assertProgramResult(t, p, "single_case", 42, 3)
			assertProgramResult(t, p, "single_case", 17, 0)
			assertProgramResult(t, p, "continue_loop", 42)
		})
	}
}

func TestCompileProgramSwitchTranslationLimit(t *testing.T) {
	requireJITHost(t)
	const caseCount = 1023
	var source strings.Builder
	source.WriteString("int many_cases(unsigned int x) { switch (x) {\n")
	for i := range caseCount {
		fmt.Fprintf(&source, "case %d: return %d;\n", i*257, i+1)
	}
	source.WriteString("default: return 0; } }\n")
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{{Source: source.String()}}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			for _, i := range []uintptr{0, caseCount / 2, caseCount - 1} {
				assertProgramResult(t, p, "many_cases", int32(i)+1, i*257)
			}
			assertProgramResult(t, p, "many_cases", 0, 1)
		})
	}
}
