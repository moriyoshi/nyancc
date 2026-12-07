package cparse_test

import (
	"context"
	"fmt"
	"strings"

	"github.com/nyanjit/nyancc/frontend/cparse"
	"github.com/nyanjit/nyancc/frontend/ctypes"
)

// Dump the layout of every struct and union a header declares, for one
// target. The numbers are the ABI's: they are what gcc prints for the same
// declarations on that target.
func Example_layout() {
	src := `
struct packet {
	char kind;
	long long id;
	unsigned flags : 3;
	unsigned mode : 5;
	double ratio;
};
union value { char c; long long i; double d; };
`
	target, _ := ctypes.TargetFor("386") // ILP32: layout only, no code generation
	unit, err := cparse.Parse(context.Background(), "packet.h", []byte(src), cparse.Config{Target: target})
	if err != nil {
		panic(err)
	}
	for sym := range unit.Filter(cparse.TagSymbol) {
		t := sym.Type
		fmt.Printf("%s: size %d, align %d\n", t, t.Size(), t.Align())
		for _, m := range t.Members() {
			if m.IsBitField {
				fmt.Printf("  %-6s bit %2d width %d\n", m.Name, m.BitOffset, m.BitWidth)
			} else {
				fmt.Printf("  %-6s offset %2d %s\n", m.Name, m.Offset, m.Type)
			}
		}
	}
	// Output:
	// struct packet: size 24, align 4
	//   kind   offset  0 char
	//   id     offset  4 long long
	//   flags  bit 96 width 3
	//   mode   bit 99 width 5
	//   ratio  offset 16 double
	// union value: size 8, align 4
	//   c      offset  0 char
	//   i      offset  0 long long
	//   d      offset  0 double
}

// List the functions a header declares, with their parameters.
func Example_functions() {
	src := `
typedef unsigned long size_t;
int open(const char *path, int flags, ...);
size_t strlen(const char *s);
static inline int clamp(int v, int lo, int hi) { return v < lo ? lo : v > hi ? hi : v; }
[[noreturn]] void die(const char *message);
`
	cfg := cparse.Config{NoStandardHeaders: true}
	unit, err := cparse.Parse(context.Background(), "api.h", []byte(src), cfg)
	if err != nil {
		panic(err)
	}
	for fn := range unit.Functions() {
		var params []string
		for _, p := range fn.Func.Params {
			params = append(params, p.Type.Declare(p.Name))
		}
		if fn.Func.Variadic {
			params = append(params, "...")
		}
		kind := "declared"
		if fn.Defined {
			kind = "defined"
		}
		fmt.Printf("%s %s(%s) -> %s [%s, line %d, noreturn=%v]\n", kind, fn.Name, strings.Join(params, ", "), fn.Func.Result, fn.Storage, fn.Pos.Line, fn.Func.Noreturn)
	}
	// Output:
	// declared open(const char *path, int flags, ...) -> int [extern, line 3, noreturn=false]
	// declared strlen(const char *s) -> unsigned long [extern, line 4, noreturn=false]
	// defined clamp(int v, int lo, int hi) -> int [static, line 5, noreturn=false]
	// declared die(const char *message) -> void [extern, line 6, noreturn=true]
}

// Syntax errors are diagnostics with a stable code, not Go errors.
func Example_diagnostics() {
	src := "int ok;\nint bad = ;\n"
	unit, err := cparse.Parse(context.Background(), "x.c", []byte(src), cparse.Config{NoStandardHeaders: true})
	fmt.Println("error:", err)
	for _, d := range unit.Diagnostics {
		fmt.Println(d)
	}
	_, found := unit.Lookup("ok")
	fmt.Println("complete:", unit.Complete, "ok declared:", found)
	// Output:
	// error: <nil>
	// x.c:2:11: error: expected an expression, got ";" [E0504]
	// complete: false ok declared: true
}

// Constants the parser folds are available as values.
func Example_constants() {
	src := `
enum { A = 1 << 4, B };
const int answer = 6 * 7;
static const double pi = 3.25;
char name[] = "nyan";
`
	unit, _ := cparse.Parse(context.Background(), "c.c", []byte(src), cparse.Config{NoStandardHeaders: true})
	for _, sym := range unit.Symbols() {
		if sym.Const == nil {
			continue
		}
		switch sym.Const.Kind {
		case cparse.ConstInt:
			fmt.Println(sym.Kind, sym.Name, "=", sym.Const.Int)
		case cparse.ConstFloat:
			f, _ := sym.Const.Float64()
			fmt.Println(sym.Kind, sym.Name, "=", f)
		case cparse.ConstString:
			fmt.Printf("%s %s = %q\n", sym.Kind, sym.Name, sym.Const.String)
		}
	}
	// Output:
	// enumerator A = 16
	// enumerator B = 17
	// object answer = 42
	// object pi = 3.25
	// object name = "nyan"
}
