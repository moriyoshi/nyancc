package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileProgramIncompleteArrays(t *testing.T) {
	requireJITHost(t)
	sources := []TranslationUnit{
		{Source: `
extern int values[];
extern int values[4];
extern int matrix[][2];
static int *third = values + 2;
static int (*row)[2] = matrix + 1;
static_assert(sizeof(values) == 4 * sizeof(int));
int read(int a[]) { return a[0]; }
int entry(void) {
    int local[] = { [5] = 11, 6 };
    char word[] = "nyancc";
    static_assert(sizeof(local) == 7 * sizeof(int));
    static_assert(sizeof(word) == 7);
    return read(local+5) + local[6] + *third + (*row)[1] + (word[6] == 0);
}
int elided(void) {
    struct Nested { int values[3]; int last; };
    struct Wrapper { struct Nested object; };
    struct Nested n = {.values[1] = 10, 11, 21};
    struct Wrapper w = {.object=n, .object.values={12}};
    struct Wrapper x = {.object=n, .object.values[2]={}};
    int a[][2] = {1, 2, 3, 4};
    static_assert(sizeof(a) == 4 * sizeof(int));
    return n.values[0] == 0 && n.values[1] + n.values[2] + n.last == 42 && a[1][1] == 4 &&
        w.object.last == 21 && w.object.values[0] == 12 && w.object.values[1] == 0 && w.object.values[2] == 0 &&
        x.object.last == 21 && x.object.values[1] == 10 && x.object.values[2] == 0;
}
`},
		{Source: `
int values[] = { [2] = 12, 5 };
int matrix[][2] = { {0, 0}, {5, 12} };
int tentative[];
`},
		{Source: `
extern int tentative[1];
int initial(void) { return tentative[0]; }
`},
	}
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			program, err := CompileProgram(sources, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer program.Close()
			assertProgramResult(t, program, "entry", 42)
			assertProgramResult(t, program, "initial", 0)
			assertProgramResult(t, program, "elided", 1)
		})
	}
}

func TestCompileProgramCompoundLiterals(t *testing.T) {
	requireJITHost(t)
	const source = `
struct Pair { int first, second; };
static struct Pair *pair = &(struct Pair){.first=1, .second=2};
static int *literal = (int[]){[2]=40, 2};

int initialized(void) {
    int calls = 0;
    static_assert(sizeof (int[2]){11, 12}[0] == sizeof(int));
    static_assert(sizeof (int[100000]){0} == 100000 * sizeof(int));
    int size = sizeof (int){++calls};
    struct Pair *p = &(struct Pair){.first=++calls, .second=8};
    p->first += 10;
    int v = (int[]){(calls < 2 ? p->first : 0), p->second}[0];
    char *text = (char[]){"nyancc"};
    return size == sizeof(int) && calls == 1 && p->first == 11 && p->second == 8 && v == 11 &&
        pair->first == 1 && pair->second == 2 && literal[2] + literal[3] == 42 &&
        text[0] == 'n' && text[6] == 0;
}

int repeated(void) {
    int n = 0, total = 0;
again:
    total += (int){++n};
    if (n < 3) goto again;
    return 7 * total;
}

int persisted(void) {
    int *count = &(static int){40};
    return ++*count;
}
`
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			program, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer program.Close()
			assertProgramResult(t, program, "initialized", 1)
			assertProgramResult(t, program, "repeated", 42)
			assertProgramResult(t, program, "persisted", 41)
			assertProgramResult(t, program, "persisted", 42)
		})
	}
}
