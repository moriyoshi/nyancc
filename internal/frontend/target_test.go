package frontend

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
)

// targetProbe depends on the target in the preprocessor (predefined macros,
// the signedness of plain char and wchar_t in #if), in declarations (long
// double, bit-field layout, wide strings) and in the layout of records.
const targetProbe = `
#if '\xff' < 0
#define CHAR_SIGN "signed"
#else
#define CHAR_SIGN "unsigned"
#endif
#if L'\xffffffff' < 0
#define WCHAR_SIGN "wsigned"
#else
#define WCHAR_SIGN "wunsigned"
#endif
#ifdef __aarch64__
#define NAME "aarch64"
#elif defined(__x86_64__)
#define NAME "x86_64"
#else
#define NAME "other"
#endif
const char *name = NAME;
const char *csign = CHAR_SIGN;
const char *wsign = WCHAR_SIGN;
unsigned long ldsize = __SIZEOF_LONG_DOUBLE__;
unsigned long ptrsize = __SIZEOF_POINTER__;
__WCHAR_TYPE__ wide = L'x';
long double ld = 1.5L;
char plain = 'a';
struct S { char a; int : 0; char b; int c : 3; unsigned d : 29; long x; };
struct T { char a; int c : 31; int d : 2; char e; };
struct W { char c; long double v; };
unsigned long f(void) { return sizeof(struct S) + sizeof(struct T) + sizeof(struct W); }
`

// describeTarget preprocesses and parses targetProbe for one architecture and
// returns everything that depends on the target as text.
func describeTarget(arch string) (string, error) {
	target := TargetFor(arch)
	tokens, err := PreprocessSourceForTarget(targetProbe, SourceOptions{Hosted: true}, target)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, tok := range tokens {
		b.WriteString(tok.Text)
		b.WriteByte(' ')
	}
	unit, err := ParseIntTranslationUnitForTargetHosted(tokens, target, true)
	if err != nil {
		return "", err
	}
	var tags []string
	for name := range unit.FileTags {
		tags = append(tags, name)
	}
	sort.Strings(tags)
	for _, name := range tags {
		rec := unit.FileTags[name]
		fmt.Fprintf(&b, "\n%s size=%d align=%d", name, rec.Bytes, rec.Alignment)
		for _, f := range rec.Fields {
			fmt.Fprintf(&b, " %s@%d:%d", f.Name, f.Offset, f.Shift)
		}
	}
	for _, obj := range unit.Objects {
		fmt.Fprintf(&b, "\nobject %s %s %d unsigned=%v", obj.Name, obj.Typ.Name, obj.Typ.Size(), obj.Typ.Unsigned)
	}
	return b.String(), nil
}

// TestTargetsInParallel parses and preprocesses the same source for amd64
// and arm64 in many goroutines at once and compares every result with the
// sequential one. It is meaningful under -race: the front end keeps no
// per-target package-level state.
func TestTargetsInParallel(t *testing.T) {
	archs := []string{"amd64", "arm64", "riscv64"}
	want := map[string]string{}
	for _, arch := range archs {
		got, err := describeTarget(arch)
		if err != nil {
			if arch == "riscv64" {
				// No long double, no bit-fields: the unit is rejected, and the
				// rejection must be the same every time.
				want[arch] = "error: " + err.Error()
				continue
			}
			t.Fatalf("%s: %v", arch, err)
		}
		want[arch] = got
	}
	if want["amd64"] == want["arm64"] {
		t.Fatal("amd64 and arm64 descriptions are identical; the probe does not depend on the target")
	}
	for _, needle := range []string{"unsigned", "aarch64", "wunsigned"} {
		if !strings.Contains(want["arm64"], needle) {
			t.Errorf("arm64 description lacks %q", needle)
		}
	}
	for _, needle := range []string{"signed", "x86_64", "wsigned"} {
		if !strings.Contains(want["amd64"], needle) {
			t.Errorf("amd64 description lacks %q", needle)
		}
	}
	const rounds = 24
	var wg sync.WaitGroup
	errs := make(chan string, len(archs)*rounds)
	for i := 0; i < rounds; i++ {
		for _, arch := range archs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				got, err := describeTarget(arch)
				if err != nil {
					got = "error: " + err.Error()
				}
				if got != want[arch] {
					errs <- fmt.Sprintf("%s: concurrent result differs from the sequential one:\n%s\nwant:\n%s", arch, got, want[arch])
				}
			}()
		}
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}
