package nyancc

// Header libraries (OpenSSL's stack.h, zlib, sqlite) define many static inline
// helpers that call external functions the program never links. An unused
// static inline function must not require those functions to exist, while a
// used one must keep working and a plain unused static function stays strict.

import (
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestAuditR5RealUnusedStaticInlineMayCallUndefined(t *testing.T) {
	audit7Run(t, false, `int missing_one(int);
int missing_two(int);
static inline int dead_leaf(int x) { return missing_one(x); }
static inline int dead_root(int x) { return dead_leaf(x) + missing_two(x); }
static inline int live_leaf(int x) { return x * 3; }
static inline int live_ptr(int x) { return x + 100; }
static int (*table[])(int) = { live_ptr };
static int use(int x) { return live_leaf(x) + table[0](1); }
int f(void) { return use(4); }
`, 113)
}

func TestAuditR5RealStaticInlineReferencedFromLiveCodeStaysChecked(t *testing.T) {
	// A static inline helper reached from live code still needs its callees.
	requireJITHost(t)
	unit := TranslationUnit{Source: `int missing_one(int);
static inline int helper(int x) { return missing_one(x); }
int f(void) { return helper(1); }
`, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}}
	prog, err := CompileProgram([]TranslationUnit{unit}, compile.TargetSpec{}, abi.C)
	if err == nil {
		prog.Close()
		t.Fatal("expected an undefined function error")
	}
	if !strings.Contains(err.Error(), "undefined function") {
		t.Fatalf("unexpected error: %v", err)
	}
}
