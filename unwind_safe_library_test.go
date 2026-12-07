//go:build linux && (amd64 || arm64 || 386)

package nyancc

// Tests of the bundled unwind-safe qsort, bsearch and call_once
// (docs/DESIGN-unwind.md 3.1, library/unwind_safe.c). Every program runs in a
// child process (see unwind_test.go): a failed guard ends the process.

import (
	"os"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func readUnwindSafeSource(t *testing.T, name string) string {
	t.Helper()
	src, err := os.ReadFile("testdata/unwind_safe/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(src)
}

func hostedUnit(source string) TranslationUnit {
	return TranslationUnit{Source: source, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}}
}

// The bundled qsort sorts exactly as glibc's does: random arrays of many
// element sizes and counts, sorted, reverse, all equal, many duplicates,
// organ pipe and sawtooth input, up to 100000 elements. The comparator
// orders whole elements, so the sorted result is unique and must be
// byte-identical with glibc's (stability is not required).
func TestUnwindSafeQsortMatchesGlibc(t *testing.T) {
	r := runUnwindUnits(t, []TranslationUnit{
		hostedUnit(readUnwindSafeSource(t, "glibc_sort.c")),
		hostedUnit(readUnwindSafeSource(t, "correctness_main.c")),
	})
	if r.code != 0 || !strings.HasPrefix(r.stdout, "ok ") {
		t.Fatalf("status %d, stdout %q, stderr %s", r.code, r.stdout, firstLines(r.stderr, 3))
	}
}

// A comparator that raises at every possible comparison, for element sizes
// that take the word-copy and byte-copy paths, with a scratch buffer on the
// stack and from malloc (a user malloc and free count the allocations): the
// handler runs, the scratch buffer is freed, and the array still holds
// exactly the original elements.
func TestUnwindSafeQsortRaiseSweep(t *testing.T) {
	for _, fl := range unwindFlavors {
		t.Run(fl.name, func(t *testing.T) {
			r := runUnwindProgram(t, readUnwindSafeSource(t, "raise_sweep.c"), fl.flavor)
			if r.code != 0 || !strings.HasPrefix(r.stdout, "ok ") {
				t.Fatalf("status %d, stdout %q, stderr %s", r.code, r.stdout, firstLines(r.stderr, 3))
			}
		})
	}
}

// An inconsistent comparator (always 1, -1, 0, random) never reads or writes
// outside the array, which sits against a PROT_NONE guard page at either end,
// and never loses an element.
func TestUnwindSafeQsortInconsistentComparator(t *testing.T) {
	r := runUnwindProgram(t, readUnwindSafeSource(t, "inconsistent.c"), abi.C)
	if r.code != 0 || !strings.HasPrefix(r.stdout, "ok ") {
		t.Fatalf("status %d, stdout %q, stderr %s", r.code, r.stdout, firstLines(r.stderr, 3))
	}
}

const unwindSafePrelude = unwindPrelude + `
static long allocs, frees;
void *malloc(size_t n) { allocs++; return calloc(1, n); }
void free(void *p) { if (p) { frees++; realloc(p, 0); } }
static int cmpint(const void *a, const void *b) { int x = *(const int *)a, y = *(const int *)b; return (x > y) - (x < y); }
static long calls, limit;
static int raising(const void *a, const void *b) { if (++calls == limit) raise(&E, 5); return cmpint(a, b); }
`

var unwindSafeCases = []unwindCase{
	// The handler of the caller runs after the clean-ups of the frames
	// between: the comparator's, the library's (the scratch buffer), the
	// caller's own.
	{name: "raise-through-qsort-runs-all-clean-ups", source: unwindSafePrelude + `
static int cmp(const void *a, const void *b) { [[nyancc::cleanup(note)]] int x = 2; raise(&E, 1); return 0; }
int main(void) {
    int v[300];
    for (int i = 0; i < 300; i++) v[i] = (i * 7919) % 300;
    try { [[nyancc::cleanup(note)]] int y = 1; qsort(v, 300, sizeof v[0], cmp); } catch (&E, int e) { printf(" caught %d allocs %ld frees %ld\n", e, allocs, frees); }
    return 0;
}`, want: "[c2][c1] caught 1 allocs 1 frees 1\n"},

	// A comparator that raises in the middle of a large merge (the scratch
	// buffer is on the heap, half the array is in it): the array is a
	// permutation afterwards, not a mixture of duplicated and lost elements.
	{name: "raise-in-the-middle-of-a-large-merge", source: unwindSafePrelude + `
int main(void) {
    enum { N = 5000 };
    static int v[N], w[N], sorted[N];
    for (int i = 0; i < N; i++) v[i] = sorted[i] = (int)((unsigned)i * 2654435761u % 100003u) * 8 + i % 8;
    qsort(sorted, N, sizeof sorted[0], cmpint);
    int total = 0;
    for (int i = 0; i < N; i++) w[i] = v[i];
    qsort(w, N, sizeof w[0], raising); total = (int)calls;
    long a0 = allocs, f0 = frees;
    int bad = 0, raised = 0;
    for (long at = total - 1; at > total / 3; at -= total / 17) {
        for (int i = 0; i < N; i++) w[i] = v[i];
        calls = 0; limit = at;
        try { qsort(w, N, sizeof w[0], raising); } catch (&E, int e) { raised++; }
        limit = 0;
        qsort(w, N, sizeof w[0], cmpint);
        for (int i = 0; i < N; i++) bad += w[i] != sorted[i];
    }
    printf("raised %d bad %d balanced %d\n", raised > 10, bad, allocs - a0 == frees - f0);
    return 0;
}`, want: "raised 1 bad 0 balanced 1\n"},

	// qsort in a comparator of qsort: the inner raise passes through both
	// sorts and both scratch buffers are freed; and an inner raise caught
	// inside the outer comparator leaves the outer sort intact.
	{name: "nested-qsort", source: unwindSafePrelude + `
static int inner[100];
static long inner_limit;
static int cmp_inner(const void *a, const void *b) { if (--inner_limit == 0) raise(&E, 9); return cmpint(a, b); }
static int outer_through(const void *a, const void *b) {
    for (int i = 0; i < 100; i++) inner[i] = 99 - i;
    qsort(inner, 100, sizeof inner[0], cmp_inner);
    return cmpint(a, b);
}
static int caught_inside;
static int outer_catching(const void *a, const void *b) {
    for (int i = 0; i < 100; i++) inner[i] = 99 - i;
    inner_limit = 50;
    try { qsort(inner, 100, sizeof inner[0], cmp_inner); } catch (&E, int e) { caught_inside++; }
    return cmpint(a, b);
}
int main(void) {
    int v[200];
    for (int i = 0; i < 200; i++) v[i] = (i * 31) % 200;
    inner_limit = 400;
    try { qsort(v, 200, sizeof v[0], outer_through); printf("no raise\n"); } catch (&E, int e) { printf("caught %d balanced %d\n", e, allocs == frees); }
    for (int i = 0; i < 200; i++) v[i] = (i * 31) % 200;
    qsort(v, 200, sizeof v[0], outer_catching);
    int ok = 1;
    for (int i = 0; i < 200; i++) ok &= v[i] == i;
    printf("sorted %d inside %d balanced %d\n", ok, caught_inside > 100, allocs == frees);
    return 0;
}`, want: "caught 9 balanced 1\nsorted 1 inside 1 balanced 1\n"},

	{name: "bsearch-finds-and-raises", source: unwindSafePrelude + `
int main(void) {
    int v[1000];
    for (int i = 0; i < 1000; i++) v[i] = i * 2;
    int found = 0, missing = 0;
    for (int k = -1; k < 2001; k++) {
        int *p = bsearch(&k, v, 1000, sizeof v[0], cmpint);
        if (k >= 0 && k % 2 == 0 && k < 2000) found += p == v + k / 2; else missing += p == 0;
    }
    printf("found %d missing %d\n", found, missing);
    int *none = bsearch(&found, 0, 0, sizeof v[0], cmpint);
    printf("empty %d\n", none == 0);
    calls = 0; limit = 3;
    int k = 501;
    try { [[nyancc::cleanup(note)]] int y = 4; bsearch(&k, v, 1000, sizeof v[0], raising); } catch (&E, int e) { printf(" caught %d after %ld\n", e, calls); }
    return 0;
}`, want: "found 1000 missing 1002\nempty 1\n[c4] caught 5 after 3\n"},

	// The address of the function is the bundled one too, and the order of
	// the includes does not matter.
	{name: "address-and-include-order", source: `
#include <stdunwind.h>
#include <stdlib.h>
#include <threads.h>
#include <stdio.h>
unwind_tag(int) E;
static int cmp(const void *a, const void *b) { raise(&E, 3); return 0; }
static void once_raise(void) { raise(&E, 4); }
int main(void) {
    void (*sort)(void *, size_t, size_t, int (*)(const void *, const void *)) = qsort;
    void *(*search)(const void *, const void *, size_t, size_t, int (*)(const void *, const void *)) = bsearch;
    void (*once)(once_flag *, void (*)(void)) = call_once;
    int v[4] = {3, 1, 2, 0};
    once_flag f = ONCE_FLAG_INIT;
    try { sort(v, 4, sizeof v[0], cmp); } catch (&E, int e) { printf("sort %d\n", e); }
    try { search(v, v, 4, sizeof v[0], cmp); } catch (&E, int e) { printf("search %d\n", e); }
    try { once(&f, once_raise); } catch (&E, int e) { printf("once %d\n", e); }
    return 0;
}`, want: "sort 3\nsearch 3\nonce 4\n"},

	{name: "call-once-runs-once-and-a-raise-resets-it", source: unwindSafePrelude + `
#include <threads.h>
static int runs, attempts;
static void body(void) { runs++; }
static void flaky(void) { attempts++; if (attempts < 3) raise(&E, attempts); runs += 10; }
int main(void) {
    once_flag a = ONCE_FLAG_INIT, b = ONCE_FLAG_INIT;
    for (int i = 0; i < 5; i++) call_once(&a, body);
    printf("runs %d\n", runs);
    for (int i = 0; i < 4; i++) {
        try { call_once(&b, flaky); printf("done at %d\n", i); } catch (&E, int e) { printf("raised %d\n", e); }
    }
    printf("runs %d attempts %d\n", runs, attempts);
    return 0;
}`, want: "runs 1\nraised 1\nraised 2\ndone at 2\ndone at 3\nruns 11 attempts 3\n"},

	{name: "call-once-with-threads", source: unwindSafePrelude + `
#include <threads.h>
#include <stdatomic.h>
static once_flag flag = ONCE_FLAG_INIT;
static atomic_int runs, attempts, done_seen, raised;
static void body(void) {
    int n = atomic_fetch_add(&attempts, 1);
    struct timespec ts = {0, 20 * 1000 * 1000};
    thrd_sleep(&ts, 0);
    if (n < 2) raise(&E, n);
    atomic_fetch_add(&runs, 1);
}
static int worker(void *arg) {
    for (;;) {
        try { call_once(&flag, body); atomic_fetch_add(&done_seen, 1); return 0; } catch (&E, int e) { atomic_fetch_add(&raised, 1); }
    }
}
int main(void) {
    thrd_t t[8];
    for (int i = 0; i < 8; i++) thrd_create(&t[i], worker, 0);
    for (int i = 0; i < 8; i++) thrd_join(t[i], 0);
    printf("runs %d attempts %d raised %d seen %d\n", atomic_load(&runs), atomic_load(&attempts), atomic_load(&raised), atomic_load(&done_seen));
    return 0;
}`, want: "runs 1 attempts 3 raised 2 seen 8\n"},
}

func TestUnwindSafeLibrary(t *testing.T) {
	for _, fl := range unwindFlavors {
		t.Run(fl.name, func(t *testing.T) {
			for _, tc := range unwindSafeCases {
				t.Run(tc.name, func(t *testing.T) { checkUnwindCase(t, tc, fl.flavor) })
			}
		})
	}
}

// Selection: only a unit that includes <stdunwind.h> is renamed, and a native
// binding the caller supplies for the name takes precedence.
func TestUnwindSafeSelection(t *testing.T) {
	const withHeader = "#include <stdlib.h>\n#include <threads.h>\n#include <stdunwind.h>\nint main(void) { return 0; }\n"
	const withoutHeader = "#include <stdlib.h>\n#include <threads.h>\nint main(void) { return 0; }\n"
	names := func(source string, symbols NativeSymbols) map[string]bool {
		unit, err := translateIntUnitForTarget(TranslationUnit{Source: source, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}}, "arm64")
		if err != nil {
			t.Fatal(err)
		}
		bindUnwindSafeLibrary([]*frontend.IntTranslationUnit{unit}, symbols)
		got := make(map[string]bool)
		for _, decl := range unit.Declarations {
			got[decl.Name] = true
		}
		return got
	}
	got := names(withHeader, NativeSymbols{})
	for _, name := range []string{"qsort", "bsearch", "call_once"} {
		if got[name] || !got[unwindSafeSymbolPrefix+name] {
			t.Errorf("with <stdunwind.h>: %s was not bound to the bundled function", name)
		}
	}
	got = names(withoutHeader, NativeSymbols{})
	for _, name := range []string{"qsort", "bsearch", "call_once"} {
		if !got[name] || got[unwindSafeSymbolPrefix+name] {
			t.Errorf("without <stdunwind.h>: %s must stay the C library's", name)
		}
	}
	got = names(withHeader, NativeSymbols{Functions: map[string]uintptr{"qsort": 1}})
	if !got["qsort"] || got[unwindSafeSymbolPrefix+"qsort"] || !got[unwindSafeSymbolPrefix+"bsearch"] {
		t.Errorf("a native binding for qsort must take precedence over the bundled one: %v", got)
	}
}
