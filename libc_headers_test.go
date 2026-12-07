package nyancc

import (
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestLibcHeaders(t *testing.T) {
	skipOnILP32Host(t)
	source := `
#include <stdlib.h>
#include <string.h>
#include <ctype.h>
#include <stddef.h>
#define NDEBUG
#include <assert.h>
int disabled_assert(void) { int x = 0; assert(++x); return x; }
#undef NDEBUG
#include <assert.h>
typedef struct { int x; } record;
typedef int *Item;
static_assert(_Generic(memchr(0, 0, 0), void *: 1, default: 0));
static_assert(_Generic(bsearch(0, 0, 0, 0, 0), void *: 1, default: 0));
static_assert(_Generic(bsearch(0, nullptr, 0, 0, 0), void *: 1, default: 0));
static_assert(_Generic(memchr((const record *)0, 0, 0), const void *: 1, default: 0));
static_assert(_Generic(memchr((record *)0, 0, 0), void *: 1, default: 0));
static_assert(_Generic(bsearch(0, (const record *)0, 0, 0, 0), const void *: 1, default: 0));
static_assert(_Generic(bsearch(0, (const volatile record *)0, 0, 0, 0), const void *: 1, default: 0));
static_assert(_Generic(bsearch(0, (const restrict Item *)0, 0, 0, 0), const void *: 1, default: 0));
static_assert(_Generic(bsearch(0, (const _Atomic(int) *)0, 0, 0, 0), const void *: 1, default: 0));
static_assert(_Generic(bsearch(0, (record *)0, 0, 0, 0), void *: 1, default: 0));
static_assert(_Generic((bsearch)(0, (const record *)0, 0, 0, 0), void *: 1, default: 0));
static_assert(sizeof(div_t)==8 && sizeof(ldiv_t)==16 && sizeof(lldiv_t)==16);
static_assert(_Generic(strchr((const char *)0, 0), const char *: 1, default: 0));
static_assert(_Generic(strchr((char *)0, 0), char *: 1, default: 0));
static_assert(_Generic(strstr((const char *)0, ""), const char *: 1, default: 0));
static_assert(_Generic(strpbrk((const char *)0, ""), const char *: 1, default: 0));
static_assert(_Generic(strrchr((const char *)0, 0), const char *: 1, default: 0));
int compare(const void *a, const void *b) { return *(const int *)a - *(const int *)b; }
int match_item(const void *a, const void *b) { (void)a; (void)b; return 0; }
int entry(void) {
    char *p = malloc(16);
    if (!p) return 0;
    int disabled = 0;
    assert(++disabled);
    strcpy(p, "aB12");
    int result = (int)strlen(p) + atoi(p+2) + isalpha('a') / isalpha('a') + toupper('a') - 'A' + (strchr(p, 'B') == p+1) + 25 - disabled - disabled_assert();
    const char *q = p;
    if (memchr(q++, 'B', 3) != p+1 || q != p+1) result = 0;
    int values[] = { 1, 2, 3 }; int key = 2; const int *base = values;
    if (bsearch(&key, base++, 3, sizeof(int), compare) != values+1 || base != values+1) result = 0;
    const volatile int *cvbase = values;
    if (bsearch(&key, cvbase++, 3, sizeof(int), compare) != values+1 || cvbase != values+1) result = 0;
    const restrict Item items[] = {values};
    const restrict Item *rbase = items;
    if (bsearch(&key, rbase++, 1, sizeof *rbase, match_item) != items || rbase != items+1) result = 0;
    free(p);
    return result;
}
`
	requireJITHost(t)
	libc, err := purego.Dlopen("libc.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Skipf("GNU libc unavailable: %v", err)
	}
	defer purego.Dlclose(libc)
	symbols := make(map[string]uintptr)
	for _, name := range []string{"malloc", "free", "strcpy", "strlen", "atoi", "isalpha", "toupper", "strchr", "memchr", "bsearch", "__assert_fail"} {
		symbols[name], err = purego.Dlsym(libc, name)
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, flavor, NativeSymbols{Functions: symbols})
		if err != nil {
			t.Fatal(err)
		}
		assertProgramResult(t, p, "entry", 42)
		p.Close()
	}
}
