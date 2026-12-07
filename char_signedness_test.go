package nyancc

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

// defaultCharUnsigned is the psABI default of plain char per target.
var defaultCharUnsigned = map[string]bool{
	"amd64": false, "386": false, "loong64": false,
	"arm64": true, "riscv64": true, "ppc64le": true,
}

var charFlags = []struct {
	name string
	flag CharSigning
}{{"default", CharDefault}, {"signed", CharSigned}, {"unsigned", CharUnsigned}}

func effectiveCharUnsigned(arch string, flag CharSigning) bool {
	switch flag {
	case CharSigned:
		return false
	case CharUnsigned:
		return true
	}
	return defaultCharUnsigned[arch]
}

// charConstantProbe checks the plain-char dependent constants of one unit.
// U is 1 when plain char is expected to be unsigned.
const charConstantProbe = `
#include <limits.h>
#define U %d
#ifdef __CHAR_UNSIGNED__
_Static_assert(U == 1, "__CHAR_UNSIGNED__ defined but char is signed");
#else
_Static_assert(U == 0, "__CHAR_UNSIGNED__ missing but char is unsigned");
#endif
_Static_assert(sizeof('a') == sizeof(int) && 'a' == 97);
_Static_assert('\xe9' == (U ? 233 : -23));
_Static_assert('\xff' == (U ? 255 : -1));
_Static_assert('ab' == 0x6162);
_Static_assert('\xff\xff' == 0xffff);
_Static_assert((char)200 == (U ? 200 : -56));
_Static_assert((char)-1 == (U ? 255 : -1));
_Static_assert(((char)200 < 0) == !U);
_Static_assert(CHAR_MIN == (U ? 0 : -128));
_Static_assert(CHAR_MAX == (U ? 255 : 127));
_Static_assert(CHAR_BIT == 8);
_Static_assert(SCHAR_MIN == -128 && SCHAR_MAX == 127 && UCHAR_MAX == 255);
_Static_assert((char)0xf0 >> 4 == (U ? 15 : -1));
_Static_assert((char)100 + (char)100 == 200);
_Static_assert(-(char)200 == (U ? -200 : 56));
_Static_assert(_Generic((char)0, char: 1, signed char: 2, unsigned char: 3, default: 0) == 1);
_Static_assert(_Generic((signed char)0, char: 1, signed char: 2, unsigned char: 3, default: 0) == 2);
_Static_assert(_Generic((unsigned char)0, char: 1, signed char: 2, unsigned char: 3, default: 0) == 3);
_Static_assert(_Generic("x"[0], char: 1, default: 0) == 1);
_Static_assert(_Generic(&"x"[0], char *: 1, signed char *: 2, unsigned char *: 3, default: 0) == 1);
int main(void) { return 0; }
`

func TestPlainCharConstantsPerTargetAndFlag(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64", "386", "riscv64", "loong64", "ppc64le"} {
		for _, f := range charFlags {
			t.Run(arch+"/"+f.name, func(t *testing.T) {
				u := 0
				if effectiveCharUnsigned(arch, f.flag) {
					u = 1
				}
				source := TranslationUnit{
					Source:  fmt.Sprintf(charConstantProbe, u),
					Options: SourceOptions{IncludeFS: StandardHeaders(), IncludePaths: []string{"."}, Hosted: true, PlainChar: f.flag},
				}
				if _, err := translateIntUnitForTarget(source, arch); err != nil {
					t.Fatal(err)
				}
				// The opposite expectation must fail: the probe is not vacuous.
				source.Source = fmt.Sprintf(charConstantProbe, 1-u)
				if _, err := translateIntUnitForTarget(source, arch); err == nil {
					t.Fatal("the probe accepted the wrong plain char signedness")
				}
			})
		}
	}
}

func TestPlainCharPredefinedMacrosPreprocess(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64", "386", "riscv64", "loong64", "ppc64le"} {
		for _, f := range charFlags {
			t.Run(arch+"/"+f.name, func(t *testing.T) {
				out, err := Preprocess("#ifdef __CHAR_UNSIGNED__\nunsigned_char\n#else\nsigned_char\n#endif\n__CHAR_BIT__\n",
					SourceOptions{PlainChar: f.flag}, compile.TargetSpec{Architecture: arch})
				if err != nil {
					t.Fatal(err)
				}
				want := "signed_char"
				if effectiveCharUnsigned(arch, f.flag) {
					want = "unsigned_char"
				}
				if got := strings.Fields(out); len(got) != 2 || got[0] != want || got[1] != "8" {
					t.Fatalf("got %q, want %s 8", out, want)
				}
			})
		}
	}
}

// -undef removes the platform macros but the char signedness stays visible
// through the front end's own model.
func TestPlainCharNoPlatformMacros(t *testing.T) {
	out, err := Preprocess("#ifdef __CHAR_UNSIGNED__\nyes\n#else\nno\n#endif\n",
		SourceOptions{PlainChar: CharUnsigned, NoPlatformMacros: true}, compile.TargetSpec{Architecture: "amd64"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) != "no" {
		t.Fatalf("got %q: -undef leaves platform macros out", out)
	}
}

// Config.Apply carries the flag into the user's options. Bundled library
// units build their own SourceOptions (standard_library.go), so they always
// compile with the target default; TestPlainCharRuntimeBehaviour exercises
// the library string functions under both flags.
func TestConfigApplyCarriesChar(t *testing.T) {
	cfg := Config{Char: CharUnsigned}
	var o SourceOptions
	cfg.Apply(&o)
	if o.PlainChar != CharUnsigned {
		t.Fatal("Apply does not carry Config.Char")
	}
}

const charRuntimeSource = `
#include <string.h>
static const char text[] = "a\xe9z";
struct B { char c : 3; };
static char make(void) { return 200; }
int t_compare(void) { char c = 200; return c < 0; }
int t_promote(void) { char c = 200; int x = c; return x; }
int t_shift(void) { char a = (char)0xf0; return a >> 4; }
int t_sum(void) { char a = 100, b = 100; return a + b; }
int t_loop(void) { int n = 0; for (const char *p = text; *p; p++) if (*p < 0) n++; return n; }
int t_memchr(void) { const char *p = memchr(text, 0xe9, 3); return p ? (int)(p - text) : -1; }
int t_strchr(void) { const char *p = strchr(text, '\xe9'); return p ? (int)(p - text) : -1; }
int t_strcmp(void) { return (strcmp("\xe9", "a") > 0) + 2 * (memcmp("\xe9", "a", 1) > 0) + 4 * (strncmp("\xe9", "a", 1) > 0); }
int t_strlen(void) { return (int)strlen(text); }
int t_const(void) { return '\xe9'; }
int t_cast(void) { return (char)200; }
int t_return(void) { return make(); }
int t_arg(int v) { char c = (char)v; return c; }
int t_param(char c) { return c; }
int t_bits(void) { struct B b; b.c = 7; return b.c; }
int t_ternary(void) { char c = 200; return c ? c : 1; }
int t_cmpchar(void) { char a = 200, b = 100; return a < b; }
int t_array(void) { char buf[4] = {(char)200, 0, 0, 0}; int r = buf[0]; return r; }
`

// charRuntimeWant returns the expected results for the given signedness.
func charRuntimeWant(unsigned bool) map[string]int32 {
	if unsigned {
		return map[string]int32{
			"t_compare": 0, "t_promote": 200, "t_shift": 15, "t_sum": 200, "t_loop": 0, "t_memchr": 1,
			"t_strchr": 1, "t_strcmp": 7, "t_strlen": 3, "t_const": 233, "t_cast": 200, "t_return": 200, "t_arg": 200,
			"t_bits": 7, "t_ternary": 200, "t_cmpchar": 0, "t_array": 200,
		}
	}
	return map[string]int32{
		"t_compare": 1, "t_promote": -56, "t_shift": -1, "t_sum": 200, "t_loop": 1, "t_memchr": 1,
		"t_strchr": 1, "t_strcmp": 7, "t_strlen": 3, "t_const": -23, "t_cast": -56, "t_return": -56, "t_arg": -56,
		"t_bits": -1, "t_ternary": -56, "t_cmpchar": 1, "t_array": -56,
	}
}

func TestPlainCharRuntimeBehaviour(t *testing.T) {
	requireJITHost(t)
	host := runtime.GOARCH
	for _, f := range charFlags {
		for _, flavor := range []struct {
			name string
			abi  abi.Flavor
		}{{"C", abi.C}, {"Go", abi.Go}} {
			t.Run(f.name+"/"+flavor.name, func(t *testing.T) {
				unsigned := effectiveCharUnsigned(host, f.flag)
				program, err := CompileProgram([]TranslationUnit{{
					Source: charRuntimeSource,
					Options: SourceOptions{Name: "char.c", IncludeFS: StandardHeaders(), IncludePaths: []string{"."}, Hosted: true,
						PlainChar: f.flag},
				}}, compile.TargetSpec{}, flavor.abi)
				if err != nil {
					t.Fatal(err)
				}
				defer program.Close()
				for name, want := range charRuntimeWant(unsigned) {
					switch name {
					case "t_arg", "t_param":
						continue
					}
					assertProgramResult(t, program, name, want)
				}
				assertProgramResult(t, program, "t_arg", charRuntimeWant(unsigned)["t_arg"], 200)
				// A char parameter is narrowed by the callee, so the caller's
				// register extension does not matter: 200 and 0x1c8 both give
				// the byte 200 (0xc8).
				assertProgramResult(t, program, "t_param", charRuntimeWant(unsigned)["t_arg"], 200)
				assertProgramResult(t, program, "t_param", charRuntimeWant(unsigned)["t_arg"], 0x1c8)
			})
		}
	}
}

// Units compiled with different flags link together: plain char is one type.
func TestPlainCharMixedFlagUnitsLink(t *testing.T) {
	requireJITHost(t)
	host := runtime.GOARCH
	other := CharSigned
	if !defaultCharUnsigned[host] {
		other = CharUnsigned
	}
	units := []TranslationUnit{
		{Source: "int count(const char *s);\nint entry(void) { return count(\"a\\xe9z\"); }\nint neg(const char *s) { return s[1] < 0; }\n",
			Options: SourceOptions{Name: "a.c", PlainChar: other}},
		{Source: "int count(const char *s) { int n = 0; while (*s) { n += (*s < 0); s++; } return n; }\nint neg(const char *);\n",
			Options: SourceOptions{Name: "b.c"}},
	}
	program, err := CompileProgram(units, compile.TargetSpec{}, abi.C)
	if err != nil {
		t.Fatal(err)
	}
	defer program.Close()
	// count runs with the default signedness of the host.
	want := int32(1)
	if defaultCharUnsigned[host] {
		want = 0
	}
	assertProgramResult(t, program, "entry", want)
}

// Concurrent sessions with different flags do not interfere: the override is
// part of the Target value, there is no global state.
func TestPlainCharConcurrentFlags(t *testing.T) {
	var wg sync.WaitGroup
	errs := make(chan error, 96)
	for i := 0; i < 96; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			arch := []string{"amd64", "arm64", "riscv64", "loong64", "ppc64le", "386"}[i%6]
			f := charFlags[(i/6)%3]
			u := 0
			if effectiveCharUnsigned(arch, f.flag) {
				u = 1
			}
			_, err := translateIntUnitForTarget(TranslationUnit{
				Source:  fmt.Sprintf(charConstantProbe, u),
				Options: SourceOptions{IncludeFS: StandardHeaders(), IncludePaths: []string{"."}, Hosted: true, PlainChar: f.flag},
			}, arch)
			if err != nil {
				errs <- fmt.Errorf("%s/%s: %w", arch, f.name, err)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestConfigCharFrontendAndArgs(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64", "386", "riscv64", "loong64", "ppc64le"} {
		for _, f := range charFlags {
			cfg := Config{Arch: arch, Char: f.flag}
			got := !cfg.Frontend().Target.PlainCharSigned()
			if want := effectiveCharUnsigned(arch, f.flag); got != want {
				t.Errorf("%s/%s: Frontend() char unsigned = %v, want %v", arch, f.name, got, want)
			}
		}
	}
	for flag, want := range map[CharSigning]string{CharSigned: "-fsigned-char", CharUnsigned: "-funsigned-char"} {
		cfg := Config{Char: flag}
		if args := strings.Join(cfg.Args(), " "); !strings.Contains(args, want) {
			t.Errorf("Args() = %q, want %s", args, want)
		}
	}
	if args := (&Config{}).Args(); strings.Contains(strings.Join(args, " "), "char") {
		t.Errorf("default Args() mention char: %q", args)
	}
}
