package nyancc

import (
	"bytes"
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func mustParse(t *testing.T, args ...string) (*Config, *Invocation) {
	t.Helper()
	cfg, inv, err := ParseArgs(args)
	if err != nil {
		t.Fatalf("ParseArgs(%q): %v", args, err)
	}
	return cfg, inv
}

func parseErr(t *testing.T, args ...string) *OptionError {
	t.Helper()
	_, _, err := ParseArgs(args)
	var oe *OptionError
	if !errors.As(err, &oe) {
		t.Fatalf("ParseArgs(%q) = %v, want an *OptionError", args, err)
	}
	return oe
}

func TestParseArgsOptionForms(t *testing.T) {
	cfg, inv := mustParse(t, "-Iinc", "-I", "inc2", "-DX=1", "-D", "Y", "-UZ", "-U", "W", "-isystem", "sys", "-isystemsys2",
		"-iquote", "q", "-idirafter", "after", "-include", "pre.h", "-ooutput", "-c", "a.c")
	if !reflect.DeepEqual(cfg.IncludeDirs, []string{"inc", "inc2"}) || !reflect.DeepEqual(cfg.SystemDirs, []string{"sys", "sys2"}) ||
		!reflect.DeepEqual(cfg.QuoteDirs, []string{"q"}) || !reflect.DeepEqual(cfg.AfterDirs, []string{"after"}) ||
		!reflect.DeepEqual(cfg.ForcedIncludes, []string{"pre.h"}) {
		t.Errorf("include options: %+v", cfg)
	}
	want := []MacroOption{DefineMacro("X=1"), DefineMacro("Y"), UndefineMacro("Z"), UndefineMacro("W")}
	if !reflect.DeepEqual(cfg.Macros, want) {
		t.Errorf("macros %+v", cfg.Macros)
	}
	if inv.Mode != ModeObject || inv.Output != "output" || !reflect.DeepEqual(inv.Inputs, []string{"a.c"}) {
		t.Errorf("invocation %+v", inv)
	}
	_, inv = mustParse(t, "-o", "out", "-c", "a.c")
	if inv.Output != "out" || inv.Mode != ModeObject {
		t.Errorf("-o out -c: %+v", inv)
	}
	_, inv = mustParse(t, "--output=x.o", "-c", "a.c")
	if inv.Output != "x.o" {
		t.Errorf("--output=: %+v", inv)
	}
	cfg, _ = mustParse(t, "--define-macro=A=2", "--define-macro", "B", "--undefine-macro=C", "--include-directory=d", "--std=c2x", "--target=aarch64-linux-gnu", "a.c", "-c")
	if !reflect.DeepEqual(cfg.Macros, []MacroOption{DefineMacro("A=2"), DefineMacro("B"), UndefineMacro("C")}) ||
		!reflect.DeepEqual(cfg.IncludeDirs, []string{"d"}) || cfg.Arch != "arm64" || cfg.OS != "linux" {
		t.Errorf("long forms: %+v", cfg)
	}
	// Old spellings.
	cfg, inv = mustParse(t, "-emit-object", "-abi", "go", "-target=amd64", "-ffreestanding", "-undef", "x.c")
	if inv.Mode != ModeEmitObject || cfg.ABI != ABIGo || cfg.Arch != "amd64" || !cfg.Freestanding || !cfg.NoPlatformMacros {
		t.Errorf("old spellings: %+v %+v", cfg, inv)
	}
	cfg, inv = mustParse(t, "-abi=c", "-target", "arm64", "-emit-go-asm", "pkg", "x.c")
	if inv.Mode != ModeEmitGoAsm || inv.GoPackage != "pkg" || cfg.Arch != "arm64" {
		t.Errorf("go asm: %+v", inv)
	}
	_, inv = mustParse(t, "-emit-syso", "pkg", "dir", "-sysroot", "root", "-ld", "ld", "-linux-system-library", "m", "x.c")
	if inv.Syso.Output != "dir" || inv.Syso.Package != "pkg" || inv.Syso.Sysroot != "root" || inv.Syso.Linker != "ld" || len(inv.Syso.SystemLibraries) != 1 {
		t.Errorf("syso: %+v", inv.Syso)
	}
	_, inv = mustParse(t, "-o", "app", "-cc", "gcc", "--sysroot=/r", "-L", "d", "-lm", "-Wl,-z,now", "-Xlinker", "-v", "-static", "a.c", "b.c")
	if inv.Mode != ModeLink || inv.Link.Driver != "gcc" || inv.Link.Sysroot != "/r" || len(inv.Inputs) != 2 ||
		!reflect.DeepEqual(inv.Link.Args, []string{"-Ld", "-lm", "-Wl,-z,now", "-Xlinker", "-v", "-static"}) ||
		!reflect.DeepEqual(inv.Link.Libraries, []string{"-Ld", "-lm"}) {
		t.Errorf("link: %+v", inv.Link)
	}
	_, inv = mustParse(t, "-x", "c", "-xnone", "a.c", "-")
	if !reflect.DeepEqual(inv.Inputs, []string{"a.c", "-"}) {
		t.Errorf("inputs %q", inv.Inputs)
	}
	for _, args := range [][]string{{"-fsyntax-only", "a.c"}, {"-E", "a.c"}} {
		_, inv = mustParse(t, args...)
		if inv.Mode != map[string]Mode{"-fsyntax-only": ModeSyntaxOnly, "-E": ModePreprocess}[args[0]] {
			t.Errorf("%v: mode %v", args, inv.Mode)
		}
	}
	_, inv = mustParse(t, "-o", "-", "-E", "a.c")
	if inv.Output != "-" || inv.Mode != ModePreprocess {
		t.Errorf("-o -: %+v", inv)
	}
}

func TestParseArgsDashDash(t *testing.T) {
	_, inv := mustParse(t, "a.c", "--", "-x", "--", "v")
	if !reflect.DeepEqual(inv.Inputs, []string{"a.c"}) || !reflect.DeepEqual(inv.ProgramArgs, []string{"-x", "--", "v"}) || inv.Mode != ModeRun {
		t.Errorf("%+v", inv)
	}
	_, inv = mustParse(t, "-c", "--", "-weird.c", "b.c")
	if !reflect.DeepEqual(inv.Inputs, []string{"-weird.c", "b.c"}) || len(inv.ProgramArgs) != 0 {
		t.Errorf("%+v", inv)
	}
	if e := parseErr(t, "-c", "a.c", "--", "x"); !strings.Contains(e.Msg, "does not accept program arguments") {
		t.Error(e)
	}
}

func TestParseArgsIgnoredAndAccepted(t *testing.T) {
	cfg, inv := mustParse(t, "-c", "-O2", "-O", "-Os", "-Og", "-O3", "-g", "-g3", "-ggdb", "-gdwarf-4", "-pipe", "-pthread", "-fPIC", "-fPIE", "-fno-pic",
		"-fno-strict-aliasing", "-fwrapv", "-fno-common", "-fvisibility=hidden", "-fstack-protector-strong", "-m64", "-march=native", "-mtune=generic",
		"-mcpu=cortex-a72", "-mabi=lp64", "-Wall", "-Wextra", "-Wshadow", "-Wno-unused", "-fmax-errors=3", "-Qunused-arguments", "-nostartfiles", "a.c")
	if inv.Mode != ModeObject || !reflect.DeepEqual(inv.Inputs, []string{"a.c"}) {
		t.Fatalf("%+v", inv)
	}
	if cfg.Freestanding || len(cfg.Macros) != 0 {
		t.Errorf("ignored options changed the config: %+v", cfg)
	}
}

func TestParseArgsStandards(t *testing.T) {
	for std, want := range map[string]Standard{"c23": StdC23, "c2x": StdC23, "iso9899:2024": StdC23, "gnu23": StdGNU23, "gnu2x": StdGNU23} {
		cfg, _ := mustParse(t, "-std="+std, "-c", "a.c")
		if cfg.Std != want {
			t.Errorf("-std=%s: %v", std, cfg.Std)
		}
	}
	for _, std := range []string{"c17", "c11", "gnu17", "c99", "c89", "c2y", "bogus"} {
		if e := parseErr(t, "-std="+std, "a.c"); e.Status != 1 || !strings.Contains(e.Msg, "-std="+std) {
			t.Errorf("-std=%s: %v", std, e)
		}
	}
}

func TestParseArgsRejections(t *testing.T) {
	for _, tc := range []struct {
		args   []string
		status int
		text   string
	}{
		{[]string{"-foo", "a.c"}, 1, "unrecognized command-line option '-foo'"},
		{[]string{"-ffreestandin", "a.c"}, 1, "did you mean '-ffreestanding'"},
		{[]string{"-S", "a.c"}, 1, "assembly output"},
		{[]string{"-m32", "a.c"}, 1, "-m32"},
		{[]string{"-shared", "a.c"}, 1, "-shared"},
		{[]string{"-x", "c++", "a.c"}, 1, "c++"},
		{[]string{"-fdiagnostics-show-option", "a.c"}, 1, "unrecognized"},
		{[]string{"-mfoo", "a.c"}, 1, "unrecognized"},
		{[]string{"-O9", "a.c"}, 1, "unrecognized"},
		{[]string{"-Wp,-MD,x", "a.c"}, 1, "not supported"},
		{[]string{"-target", "x86_64-apple-darwin", "-c", "a.c"}, 1, "operating system"},
		{[]string{"-target", "sparc-linux-gnu", "-c", "a.c"}, 1, "architecture"},
		{[]string{"a.o"}, 1, "object file"},
		{[]string{"-c", "a.cpp"}, 1, "C++"},
		{nil, 2, "no input files"},
		{[]string{"-o"}, 2, "missing filename after '-o'"},
		{[]string{"-I"}, 2, "missing"},
		{[]string{"-D"}, 2, "-D requires a macro name"},
		{[]string{"-fdiagnostics-color=sometimes", "a.c"}, 2, "auto"},
		{[]string{"-fmax-include-depth=x", "a.c"}, 2, "positive"},
		{[]string{"-c", "-o", "x", "a.c", "b.c"}, 2, "multiple files"},
		{[]string{"-c", "-emit-object", "a.c"}, 2, "cannot be combined"},
		{[]string{"-emit-raw", "-emit-object", "a.c"}, 2, "cannot be combined"},
		{[]string{"-emit-object", "-o", "x", "a.c"}, 2, "cannot be combined"},
		{[]string{"-MF", "x", "a.c"}, 2, "-MF"},
		{[]string{"-target", "arm64", "a.c"}, 2, "-target requires"},
		{[]string{"-lm", "a.c"}, 2, "require -o"},
		{[]string{"-nostdlib", "a.c"}, 2, "-nostdlib requires"},
		{[]string{"-o", "x", "-abi", "go", "a.c"}, 2, "C ABI"},
		{[]string{"-emit-go-asm"}, 2, "package name"},
		{[]string{"-emit-raw", "a.c", "b.c"}, 2, "one source"},
	} {
		e := parseErr(t, tc.args...)
		if e.Status != tc.status || !strings.Contains(e.Msg, tc.text) {
			t.Errorf("%q: status %d, %q; want %d containing %q", tc.args, e.Status, e.Msg, tc.status, tc.text)
		}
	}
}

func TestParseArgsInfo(t *testing.T) {
	for args, want := range map[string]Info{"--help": InfoHelp, "-h": InfoHelp, "--version": InfoVersion, "-dumpmachine": InfoDumpMachine, "-dumpversion": InfoDumpVersion, "-v": InfoVersion} {
		_, inv := mustParse(t, args)
		if inv.Info != want {
			t.Errorf("%s: %v", args, inv.Info)
		}
	}
	_, inv := mustParse(t, "-v", "a.c")
	if !inv.Verbose || inv.Info != InfoNone {
		t.Errorf("%+v", inv)
	}
}

func TestResponseFiles(t *testing.T) {
	dir := t.TempDir()
	inner := filepath.Join(dir, "inner.rsp")
	os.WriteFile(inner, []byte("-DINNER=1\n"), 0o644)
	outer := filepath.Join(dir, "outer.rsp")
	os.WriteFile(outer, []byte("-DA='b c' -D\"Q=\\\"x y\\\"\"  -I \"my dir\" @"+inner+"\n  -DE=\"\" a.c # not a comment\n"), 0o644)
	cfg, inv := mustParse(t, "-c", "@"+outer, "-DLAST")
	want := []MacroOption{DefineMacro("A=b c"), DefineMacro(`Q="x y"`), DefineMacro("INNER=1"), DefineMacro("E="), DefineMacro("LAST")}
	if !reflect.DeepEqual(cfg.Macros, want) {
		t.Errorf("macros %+v", cfg.Macros)
	}
	if !reflect.DeepEqual(cfg.IncludeDirs, []string{"my dir"}) {
		t.Errorf("include %q", cfg.IncludeDirs)
	}
	if !reflect.DeepEqual(inv.Inputs, []string{"a.c", "#", "not", "a", "comment"}[:1]) && len(inv.Inputs) != 5 {
		t.Errorf("inputs %q", inv.Inputs)
	}
	// An unreadable response file stays a literal argument (an input here).
	_, inv = mustParse(t, "-c", "@"+filepath.Join(dir, "missing"))
	if len(inv.Inputs) != 1 || !strings.HasPrefix(inv.Inputs[0], "@") {
		t.Errorf("%q", inv.Inputs)
	}
	// Not expanded after "--".
	_, inv = mustParse(t, "a.c", "--", "@"+inner)
	if !reflect.DeepEqual(inv.ProgramArgs, []string{"@" + inner}) {
		t.Errorf("%q", inv.ProgramArgs)
	}
	// A loop is cut off.
	loop := filepath.Join(dir, "loop.rsp")
	os.WriteFile(loop, []byte("@"+loop), 0o644)
	if e := parseErr(t, "@"+loop); !strings.Contains(e.Msg, "nested") {
		t.Error(e)
	}
	if got := SplitResponseFile(`a "b c" 'd e' f\ g "" h"i"`); !reflect.DeepEqual(got, []string{"a", "b c", "d e", "f g", "", "hi"}) {
		t.Errorf("%q", got)
	}
}

func TestWarningOptions(t *testing.T) {
	cfg, _ := mustParse(t, "-c", "-Wall", "-Wno-cpp", "-Werror", "-Wno-error=pragmas", "-Wno-foo", "-Werror=deprecated-declarations", "-Wunknown-thing", "a.c")
	p := cfg.Warnings
	if !p.Error || p.Suppress {
		t.Fatalf("%+v", p)
	}
	check := func(name string, report, asError bool) {
		t.Helper()
		if r, e := p.Decide(name); r != report || e != asError {
			t.Errorf("%s: report %v error %v", name, r, e)
		}
	}
	check(WarnCpp, false, false)
	check(WarnPragmas, true, false)
	check(WarnDeprecated, true, true)
	check(WarnUnusedResult, true, true)
	cfg, _ = mustParse(t, "-c", "-w", "-Werror", "a.c")
	if r, _ := cfg.Warnings.Decide(WarnCpp); r {
		t.Error("-w reported a warning")
	}
	cfg, _ = mustParse(t, "-c", "-Werror", "-Wno-error", "a.c")
	if _, e := cfg.Warnings.Decide(WarnCpp); e {
		t.Error("-Wno-error left -Werror on")
	}
	cfg, _ = mustParse(t, "-c", "-pedantic-errors", "a.c")
	if _, e := cfg.Warnings.Decide(WarnNyanccExtension); !e {
		t.Error("-pedantic-errors")
	}
	var out bytes.Buffer
	cfg, _ = mustParse(t, "-c", "-Werror=cpp", "-Wno-pragmas", "a.c")
	sink := cfg.NewWarningSink(&out)
	sink.Warn("x.c:1:2: #warning hello")
	sink.Warn("x.c:2:2: #pragma pack requires parentheses; ignored")
	sink.Warn("x.c:3:1: warning: 'f' is deprecated")
	if sink.Errors() != 1 || !strings.Contains(out.String(), "[-Werror=cpp]") || strings.Contains(out.String(), "pragma pack") || !strings.Contains(out.String(), "'f' is deprecated") {
		t.Errorf("errors %d, output %q", sink.Errors(), out.String())
	}
	for msg, name := range map[string]string{
		"a.c:1:1: #warning x": WarnCpp, "a.c:1:1: warning: ignoring return value of 'f', declared with attribute nodiscard": WarnUnusedResult,
		"a.c:1:1: warning: nothing in the body of this try can raise (no raise), so no catch clause can ever run": WarnTryUnreachable,
		"a.c:1:1: backslash-newline at end of file":                                                               WarnBackslashNewlineEOF, "a.c:1:1: warning: brace-delimited escape \\u{...} is a Nyancc extension": WarnNyanccExtension,
		"something else": "other",
	} {
		if got := ClassifyWarning(msg); got != name {
			t.Errorf("%q classified %q, want %q", msg, got, name)
		}
	}
}

func TestParseTarget(t *testing.T) {
	for in, want := range map[string]string{
		"arm64": "arm64", "aarch64": "arm64", "aarch64-linux-gnu": "arm64", "x86_64-linux-gnu": "amd64", "x86_64-pc-linux-gnu": "amd64",
		"riscv64-linux-gnu": "riscv64", "riscv64-unknown-linux-gnu": "riscv64", "loongarch64-linux-gnu": "loong64", "powerpc64le-linux-gnu": "ppc64le",
		"ppc64le": "ppc64le", "amd64": "amd64", "nosuch": "nosuch", "x86_64-linux-musl": "amd64", "i686-linux-gnu": "386",
	} {
		got, _, err := ParseTarget(in)
		if err != nil || got != want {
			t.Errorf("ParseTarget(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"sparc-linux-gnu", "x86_64-apple-darwin", "aarch64-w64-mingw32"} {
		if _, _, err := ParseTarget(in); err == nil {
			t.Errorf("ParseTarget(%q) succeeded", in)
		}
	}
	if TripleOf("arm64") != "aarch64-linux-gnu" || TripleOf("amd64") != "x86_64-linux-gnu" {
		t.Error("TripleOf")
	}
}

// The call frame information of objects is on unless one of the
// -f[no-][asynchronous-]unwind-tables options turns it off; the last wins.
func TestUnwindTablesOptions(t *testing.T) {
	for _, tc := range []struct {
		args []string
		off  bool
	}{
		{nil, false},
		{[]string{"-fno-asynchronous-unwind-tables"}, true},
		{[]string{"-fno-unwind-tables"}, true},
		{[]string{"-fno-unwind-tables", "-fasynchronous-unwind-tables"}, false},
		{[]string{"-fno-asynchronous-unwind-tables", "-funwind-tables"}, false},
		{[]string{"-funwind-tables", "-fno-asynchronous-unwind-tables"}, true},
	} {
		cfg, _ := mustParse(t, append(tc.args, "-c", "a.c")...)
		if cfg.NoUnwindTables != tc.off {
			t.Errorf("%q: NoUnwindTables = %v, want %v", tc.args, cfg.NoUnwindTables, tc.off)
		}
		var o SourceOptions
		cfg.Apply(&o)
		if o.NoUnwindTables != tc.off {
			t.Errorf("%q: SourceOptions.NoUnwindTables = %v, want %v", tc.args, o.NoUnwindTables, tc.off)
		}
	}
}

func TestConfigRoundTrip(t *testing.T) {
	for _, line := range []string{
		"-c a.c",
		"-std=gnu23 -ffreestanding -undef -DA=1 -UB -DC -I x -I y -isystem s -iquote q -idirafter d -include p.h -nostdinc -c a.c",
		"-target riscv64-linux-gnu -abi go -funwind-longjmp -fblunt-setjmp-memory -fucontext-no-sigmask -emit-object a.c",
		"-w -Werror -pedantic -pedantic-errors -Wno-cpp -Werror=pragmas -Wno-error=unused-result -Wextra -c a.c",
		"-fdiagnostics-color=always -fmax-include-depth=7 -fmax-source-bytes=1000 -c a.c",
		"-fdiagnostics-color=never -c a.c",
		"-fsigned-char -c a.c",
		"-funsigned-char -fsigned-char -c a.c",
		"-target riscv64-linux-gnu -fsigned-char -funsigned-char -c a.c",
		"-fno-asynchronous-unwind-tables -c a.c",
		"-fno-unwind-tables -fasynchronous-unwind-tables -c a.c",
	} {
		cfg, _ := mustParse(t, strings.Fields(line)...)
		again, _, err := ParseArgs(append(cfg.Args(), "-c", "a.c"))
		if err != nil {
			t.Errorf("%q: Args() %q: %v", line, cfg.Args(), err)
			continue
		}
		// The second command differs only in the mode, which Config does not hold.
		if !reflect.DeepEqual(cfg, again) {
			t.Errorf("%q: round trip\n got %+v\nwant %+v\nargs %q", line, again, cfg, cfg.Args())
		}
	}
}

func TestConfigValidateAndTarget(t *testing.T) {
	var c Config
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.TargetSpec().Architecture != "" {
		t.Error("zero Config is not the host")
	}
	c.OS = "windows"
	if c.Validate() == nil {
		t.Error("windows accepted")
	}
	if (&Config{Limits: Limits{MaxSourceBytes: 5}}).SourceLimit() != 5 || (&Config{}).SourceLimit() != DefaultMaxSourceBytes {
		t.Error("SourceLimit")
	}
}

func TestConfigUnitOptions(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	src := write("main.c", "#include \"quote.h\"\n#include <angle.h>\nint v = Q + A + PRE;\n")
	write("iq/quote.h", "#define Q 1\n")
	write("inc/angle.h", "#define A 10\n")
	write("pre.h", "#define PRE 100\n")
	write("iq/nested.h", "#include \"quote.h\"\n")
	cfg := &Config{QuoteDirs: []string{filepath.Join(dir, "iq")}, IncludeDirs: []string{filepath.Join(dir, "inc")}, ForcedIncludes: []string{filepath.Join(dir, "pre.h")}}
	var seen []string
	opts, search := cfg.UnitOptions(src, nil)
	opts.IncludeObserver = func(p string) { seen = append(seen, p) }
	text, err := Preprocess("#include \"quote.h\"\n#include <angle.h>\nint v = Q + A + PRE;\n", opts, cfg.TargetSpec())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "int v = 1 + 10 + 100 ;") {
		t.Errorf("output %q", text)
	}
	var real []string
	for _, s := range seen {
		r, _ := search.Real(s)
		real = append(real, filepath.Base(r))
	}
	if !reflect.DeepEqual(real, []string{"pre.h", "quote.h", "angle.h"}) {
		t.Errorf("included %q", real)
	}
	// -iquote is not searched by <>.
	opts, _ = cfg.UnitOptions(src, nil)
	if _, err := Preprocess("#include <quote.h>\n", opts, cfg.TargetSpec()); err == nil {
		t.Error("-iquote directory searched for an angle include")
	}
	// -nostdinc removes the nyancc headers.
	cfg.NoStdInc = true
	opts, _ = cfg.UnitOptions(src, nil)
	if _, err := Preprocess("#include <stddef.h>\n", opts, cfg.TargetSpec()); err == nil {
		t.Error("-nostdinc still found <stddef.h>")
	}
	cfg.NoStdInc = false
	opts, _ = cfg.UnitOptions(src, nil)
	if _, err := Preprocess("#include <stddef.h>\n", opts, cfg.TargetSpec()); err != nil {
		t.Error(err)
	}
	if opts.Hosted != true {
		t.Error("hosted default")
	}
	cfg.Freestanding = true
	opts, _ = cfg.UnitOptions(src, nil)
	if opts.Hosted {
		t.Error("freestanding")
	}
	cfg.Limits.MaxIncludeDepth = 1
	opts, _ = cfg.UnitOptions(src, nil)
	opts.Name = "source/main.c"
	if _, err := Preprocess("#include \"nested.h\"\n", opts, cfg.TargetSpec()); err == nil || !strings.Contains(err.Error(), "depth") {
		t.Errorf("include depth limit: %v", err)
	}
}

func TestPreprocessOutput(t *testing.T) {
	text, err := Preprocess("#define F(x) x+x\nint a = F(1);\n  int  b;\nvoid f(void) { return; }\n", SourceOptions{Hosted: true}, (&Config{}).TargetSpec())
	if err != nil {
		t.Fatal(err)
	}
	if text != "int a = 1 + 1 ;\nint b ;\nvoid f ( void ) { return ; }\n" && !strings.HasPrefix(text, "int a = 1 + 1;") {
		// The exact spacing is documented as approximate; check tokens.
		got := strings.Fields(text)
		want := strings.Fields("int a = 1+1; int b; void f(void) { return; }")
		if strings.Join(got, "") != strings.Join(want, "") {
			t.Errorf("preprocessed %q", text)
		}
	}
	if strings.Count(text, "\n") < 3 {
		t.Errorf("lines were joined: %q", text)
	}
}

// Random argument vectors never panic and always give a result or an *OptionError.
func TestParseArgsRandomNeverPanics(t *testing.T) {
	pieces := []string{"-c", "-o", "-", "--", "-D", "-U", "-I", "-x", "c", "none", "-std=c23", "-std=", "-W", "-Wl,", "-Werror=", "-Wno-", "-f", "-fno-", "-m", "-O", "-g",
		"-target", "--target=", "-emit-go-asm", "-emit-syso", "-emit-raw", "-layout", "x=y", "a.c", "b.o", "@", "@/nonexistent", "-MF", "-MD", "-E", "-S", "-v", "--help",
		"", "-l", "-L", "-lm", "-Xlinker", "-abi", "go", "-sysroot", "-cc", "-include", "-isystem", "-iquote", "-M", "-MT", "-ffreestanding", "-fmax-include-depth=", "5", "=", "-D=", "--std=c23"}
	r := rand.New(rand.NewSource(1))
	for i := 0; i < 30000; i++ {
		n := r.Intn(8)
		args := make([]string, n)
		for j := range args {
			args[j] = pieces[r.Intn(len(pieces))]
			if r.Intn(6) == 0 {
				args[j] += pieces[r.Intn(len(pieces))]
			}
		}
		cfg, inv, err := ParseArgs(args)
		if err != nil {
			var oe *OptionError
			if !errors.As(err, &oe) || oe.Status < 1 || oe.Status > 2 || cfg != nil || inv != nil {
				t.Fatalf("%q: %v", args, err)
			}
			continue
		}
		if cfg == nil || inv == nil {
			t.Fatalf("%q: nil result", args)
		}
		if inv.Info == InfoNone && len(inv.Inputs) == 0 {
			t.Fatalf("%q: no inputs and no error", args)
		}
	}
}

func FuzzParseArgs(f *testing.F) {
	f.Add("-c -O2 -DX=1 a.c")
	f.Add("-o - -E -x c -")
	f.Fuzz(func(t *testing.T, line string) {
		args := SplitResponseFile(line)
		for i, a := range args {
			if strings.HasPrefix(a, "@") {
				args[i] = "-" + a // never read files
			}
		}
		ParseArgs(args)
	})
}
