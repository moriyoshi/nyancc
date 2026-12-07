package nyancc

import (
	"runtime"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestStdlibC23Utilities(t *testing.T) {
	requireJITHost(t)
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("automatic GNU libc binding requires amd64 or arm64")
	}
	const source = `
#include <stdlib.h>
static_assert(__STDC_VERSION_STDLIB_H__ == 202311L);
static_assert(sizeof(wchar_t) == sizeof(int));
static once_flag flag = ONCE_FLAG_INIT;
static int once_count;
static void init(void) { ++once_count; }
static int compare(const void *a, const void *b) {
    return *(const int *)a - *(const int *)b;
}
int entry(void) {
    char *end;
    if (strtol("123x", &end, 10) != 123 || *end != 'x') return 1;
    if (strtod("1.5x", &end) != 1.5 || *end != 'x') return 2;
    wchar_t wide[4]; char bytes[4];
    if (mbstowcs(wide, "abc", 4) != 3 || wcstombs(bytes, wide, 4) != 3 || bytes[1] != 'b') return 3;
    int *a = malloc(4 * sizeof(int));
    if (!a) return 4;
    a[0]=3; a[1]=1; a[2]=4; a[3]=2;
    qsort(a, 4, sizeof(int), compare);
    int key = 3;
    if (a[0] != 1 || *(int *)bsearch(&key, a, 4, sizeof(int), compare) != 3) return 5;
    if (memalignment(a) < alignof(int) || memalignment(0) != 0) return 6;
    free_sized(a, 4 * sizeof(int));
    void *p = aligned_alloc(64, 64);
    if (!p || memalignment(p) < 64) return 7;
    free_aligned_sized(p, 64, 64);
    call_once(&flag, init); call_once(&flag, init);
    if (once_count != 1) return 8;
    return 42;
}
`
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, flavor)
		if err != nil {
			t.Fatal(err)
		}
		assertProgramResult(t, p, "entry", 42)
		p.Close()
	}
}

func TestStdlibHeadersBothOrders(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		for _, source := range []string{
			"#include <stdlib.h>\n#include <threads.h>\n",
			"#include <threads.h>\n#include <stdlib.h>\n",
		} {
			source += "static_assert(__STDC_VERSION_STDLIB_H__ == 202311L);\nonce_flag f = ONCE_FLAG_INIT;\nint size(void) { return sizeof(wchar_t); }\n"
			_, err := translateIntUnitForTarget(TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}, arch)
			if err != nil {
				t.Fatalf("%s: %v", arch, err)
			}
		}
	}
}
