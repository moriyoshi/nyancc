package nyancc

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

// Version is the version text printed by --version.
const Version = "nyancc 0.1 (C23 frontend, nyanjit backend)"

// Mode says what the command does with its inputs.
type Mode int

const (
	ModeRun          Mode = iota // JIT-compile and run main (no -c, -o, -E, -emit-*)
	ModeLink                     // -o FILE: link a Linux executable
	ModeObject                   // -c: one relocatable object per input
	ModePreprocess               // -E, -M, -MM: preprocess only
	ModeSyntaxOnly               // -fsyntax-only: compile, discard
	ModeEmitRaw                  // -emit-raw
	ModeEmitObject               // -emit-object (one object for all inputs, to stdout)
	ModeEmitGoAsm                // -emit-go-asm PACKAGE
	ModeEmitGoDecl               // -emit-go-decl PACKAGE
	ModeEmitGoLayout             // -emit-go-layout PACKAGE
	ModeEmitSyso                 // -emit-syso PACKAGE DIR
)

// Info is an informational request that needs no input.
type Info int

const (
	InfoNone Info = iota
	InfoHelp
	InfoVersion
	InfoDumpMachine
	InfoDumpVersion
)

// LinkOptions are the driver-only link settings (-o executables).
type LinkOptions struct {
	// Driver is the system compiler driver used to link (-cc). Empty selects
	// the host's cc or the cross compiler for the target.
	Driver string
	// Sysroot is --sysroot / -sysroot for the link and for -emit-syso.
	Sysroot string
	// NoStdLib is -nostdlib: a static executable from a freestanding _start.
	NoStdLib bool
	// Args are -L, -l, -Wl,..., -Xlinker, -static, -nostartfiles and the like,
	// in command-line order, passed to the link driver.
	Args []string
	// Libraries is the -L and -l subset of Args.
	Libraries []string
}

// DepOptions are the -M family: Makefile dependency output.
type DepOptions struct {
	// Only (-M, -MM) writes the rule instead of compiling.
	Only bool
	// Write (-MD, -MMD) writes the rule to File as a side effect of compiling.
	Write bool
	// NoSystem (-MM, -MMD) leaves out headers found in system directories
	// (-isystem) and the built-in ones.
	NoSystem bool
	File     string   // -MF
	Targets  []string // -MT (as is) and -MQ (quoted)
	Quoted   []bool
	Phony    bool // -MP
}

// Invocation is what the command line says besides the Config: the inputs,
// what to do with them and where the result goes.
type Invocation struct {
	Mode   Mode
	Info   Info
	Inputs []string // "-" is standard input
	// Output is the -o operand ("" for none, "-" for standard output).
	Output string
	// ProgramArgs follow "--" in run mode and become argv[1:].
	ProgramArgs   []string
	GoPackage     string
	Layouts       []GoLayoutCheck
	LayoutC       string
	GoSystemStack bool
	Syso          SysoOptions
	Link          LinkOptions
	Deps          DepOptions
	// Verbose is -v.
	Verbose bool
}

// ObjectPath returns where -c writes the object for input: -o, else the
// input's base name with .o (in the current directory, as gcc does).
func (inv *Invocation) ObjectPath(input string) string {
	if inv.Output != "" {
		return inv.Output
	}
	return replaceExt(input, ".o")
}

// DepFile returns the -MD/-MMD output file for input: -MF, else the output
// path (or the input's base name) with .d.
func (inv *Invocation) DepFile(input string) string {
	if inv.Deps.File != "" {
		return inv.Deps.File
	}
	if inv.Output != "" && inv.Output != "-" {
		return replaceExt(inv.Output, ".d")
	}
	return replaceExt(input, ".d")
}

func replaceExt(file, ext string) string {
	if file == "-" {
		file = "stdin"
	}
	base := filepath.Base(file)
	return strings.TrimSuffix(base, filepath.Ext(base)) + ext
}

// OptionError is a command-line error. Status is the process exit status:
// 1 for an unrecognized or unsupported option, 2 for misuse (a missing
// operand, conflicting options, no input).
type OptionError struct {
	Msg    string
	Status int
}

func (e *OptionError) Error() string { return e.Msg }

func usageErrorf(format string, args ...any) error {
	return &OptionError{Msg: fmt.Sprintf(format, args...), Status: 2}
}

func rejectf(format string, args ...any) error {
	return &OptionError{Msg: fmt.Sprintf(format, args...), Status: 1}
}

type optKind int

const (
	kFlag        optKind = iota // exactly name
	kSeparate                   // name VALUE
	kJoined                     // nameVALUE (the name includes any '=')
	kJoinedOrSep                // nameVALUE or name VALUE
	kValue                      // name=VALUE or name VALUE
)

type option struct {
	name   string
	kind   optKind
	handle func(p *cliParser, name, value string) error
}

type cliParser struct {
	cfg  *Config
	inv  *Invocation
	args []string
	i    int

	cflag, hostedSet bool
	emit             string // the explicit mode option, for messages
	language         string // -x
	sawDash          bool
}

// next returns the operand of the option being parsed.
func (p *cliParser) next(format string, args ...any) (string, error) {
	if p.i+1 >= len(p.args) {
		return "", usageErrorf(format, args...)
	}
	p.i++
	return p.args[p.i], nil
}

func (p *cliParser) setMode(m Mode, spelling string) error {
	if p.inv.Mode != ModeRun && p.inv.Mode != m {
		return usageErrorf("%s and %s cannot be combined", p.emit, spelling)
	}
	if p.inv.Mode == ModeRun || p.emit == "" {
		p.emit = spelling
	}
	p.inv.Mode = m
	return nil
}

var options []option
var exactOptions map[string]*option
var prefixOptions []*option

func init() {
	options = buildOptions()
	exactOptions = make(map[string]*option)
	for i := range options {
		o := &options[i]
		switch o.kind {
		case kFlag, kSeparate, kValue, kJoinedOrSep:
			exactOptions[o.name] = o
		}
		if o.kind == kJoined || o.kind == kJoinedOrSep {
			prefixOptions = append(prefixOptions, o)
		}
	}
	sort.SliceStable(prefixOptions, func(i, j int) bool { return len(prefixOptions[i].name) > len(prefixOptions[j].name) })
}

func ignore(*cliParser, string, string) error { return nil }

func buildOptions() []option {
	var o []option
	add := func(kind optKind, h func(*cliParser, string, string) error, names ...string) {
		for _, n := range names {
			o = append(o, option{n, kind, h})
		}
	}
	// Ignored with no effect; see docs/CLI.md.
	add(kFlag, ignore, "-pipe", "-pthread", "-Qunused-arguments")
	add(kJoined, ignore, "-mabi=", "-march=", "-mtune=", "-mcpu=", "-Wa,")
	add(kFlag, func(p *cliParser, n, v string) error { p.cfg.Warnings.Suppress = true; return nil }, "-w")
	add(kFlag, func(p *cliParser, n, v string) error {
		p.cfg.Warnings.Pedantic = true
		return nil
	}, "-pedantic", "--pedantic")
	add(kFlag, func(p *cliParser, n, v string) error {
		p.cfg.Warnings.Pedantic, p.cfg.Warnings.PedanticErrors = true, true
		return nil
	}, "-pedantic-errors")
	add(kJoined, func(p *cliParser, n, v string) error {
		switch v {
		case "", "0", "1", "2", "3", "s", "g", "fast", "z":
			return nil
		}
		return unrecognized("-O" + v)
	}, "-O")
	add(kJoined, ignore, "-g")
	add(kJoined, mOption, "-m")
	add(kJoined, fOption, "-f")
	add(kJoined, wOption, "-W")
	add(kJoined, func(p *cliParser, n, v string) error {
		return rejectf("preprocessor pass-through option '%s%s' is not supported", n, v)
	}, "-Wp,")
	add(kJoined, func(p *cliParser, n, v string) error {
		p.inv.Link.Args = append(p.inv.Link.Args, n+v)
		return nil
	}, "-Wl,")
	add(kSeparate, func(p *cliParser, n, v string) error {
		p.inv.Link.Args = append(p.inv.Link.Args, "-Xlinker", v)
		return nil
	}, "-Xlinker")
	add(kFlag, func(p *cliParser, n, v string) error { p.inv.Link.Args = append(p.inv.Link.Args, n); return nil },
		"-static", "-nostartfiles", "-nodefaultlibs", "-rdynamic", "-pie", "-no-pie", "-s")
	add(kFlag, func(p *cliParser, n, v string) error {
		return rejectf("'%s' is not supported (nyancc cannot produce shared objects or static PIE)", n)
	}, "-shared", "-static-pie", "-symbolic")
	add(kFlag, func(p *cliParser, n, v string) error { p.inv.Link.NoStdLib = true; return nil }, "-nostdlib")
	add(kFlag, func(p *cliParser, n, v string) error { p.cfg.NoStdInc = true; return nil }, "-nostdinc")
	add(kFlag, func(p *cliParser, n, v string) error { p.cfg.NoPlatformMacros = true; return nil }, "-undef")
	add(kFlag, func(p *cliParser, n, v string) error { p.cfg.Freestanding = true; p.hostedSet = true; return nil }, "-ffreestanding")
	add(kFlag, func(p *cliParser, n, v string) error { p.cfg.Freestanding = false; p.hostedSet = true; return nil }, "-fhosted")
	add(kFlag, func(p *cliParser, n, v string) error { p.inv.Verbose = true; return nil }, "-v")
	add(kFlag, func(p *cliParser, n, v string) error { p.inv.Info = InfoHelp; return nil }, "-h", "--help", "-help")
	add(kFlag, func(p *cliParser, n, v string) error { p.inv.Info = InfoVersion; return nil }, "--version", "-version")
	add(kFlag, func(p *cliParser, n, v string) error { p.inv.Info = InfoDumpMachine; return nil }, "-dumpmachine")
	add(kFlag, func(p *cliParser, n, v string) error { p.inv.Info = InfoDumpVersion; return nil }, "-dumpversion")
	add(kFlag, func(p *cliParser, n, v string) error { p.cflag = true; return nil }, "-c")
	add(kFlag, func(p *cliParser, n, v string) error {
		return rejectf("assembly output (-S) is not supported; use -c for an object, -emit-go-asm for Go assembly, or -E to preprocess")
	}, "-S")
	add(kFlag, func(p *cliParser, n, v string) error { return p.setMode(ModePreprocess, "-E") }, "-E")
	add(kFlag, func(p *cliParser, n, v string) error { return p.setMode(ModeSyntaxOnly, "-fsyntax-only") }, "-fsyntax-only")
	add(kFlag, func(p *cliParser, n, v string) error {
		p.inv.Deps.Only = true
		p.inv.Deps.NoSystem = n == "-MM"
		return p.setMode(ModePreprocess, "-E")
	}, "-M", "-MM")
	add(kFlag, func(p *cliParser, n, v string) error {
		p.inv.Deps.Write = true
		p.inv.Deps.NoSystem = n == "-MMD"
		return nil
	}, "-MD", "-MMD")
	add(kFlag, func(p *cliParser, n, v string) error { p.inv.Deps.Phony = true; return nil }, "-MP")
	add(kFlag, ignore, "-MG")
	add(kJoinedOrSep, func(p *cliParser, n, v string) error { p.inv.Deps.File = v; return nil }, "-MF")
	add(kJoinedOrSep, func(p *cliParser, n, v string) error {
		p.inv.Deps.Targets = append(p.inv.Deps.Targets, v)
		p.inv.Deps.Quoted = append(p.inv.Deps.Quoted, n == "-MQ")
		return nil
	}, "-MT", "-MQ")
	add(kJoinedOrSep, func(p *cliParser, n, v string) error {
		if v == "" {
			return usageErrorf("missing filename after '-o'")
		}
		p.inv.Output = v
		return nil
	}, "-o")
	add(kJoinedOrSep, func(p *cliParser, n, v string) error {
		switch v {
		case "c", "none":
			p.language = v
			return nil
		}
		return rejectf("language '%s' is not supported (nyancc compiles C only: -x c)", v)
	}, "-x")
	add(kJoinedOrSep, func(p *cliParser, n, v string) error {
		if v == "" {
			return usageErrorf("missing macro name after '%s'", n)
		}
		p.cfg.Macros = append(p.cfg.Macros, map[bool]func(string) MacroOption{false: DefineMacro, true: UndefineMacro}[n == "-U"](v))
		return nil
	}, "-D", "-U")
	add(kValue, func(p *cliParser, n, v string) error {
		if v == "" {
			return usageErrorf("missing macro name after '%s'", n)
		}
		p.cfg.Macros = append(p.cfg.Macros, DefineMacro(v))
		return nil
	}, "--define-macro")
	add(kValue, func(p *cliParser, n, v string) error {
		if v == "" {
			return usageErrorf("missing macro name after '%s'", n)
		}
		p.cfg.Macros = append(p.cfg.Macros, UndefineMacro(v))
		return nil
	}, "--undefine-macro")
	dirOption := func(dst func(*Config) *[]string) func(*cliParser, string, string) error {
		return func(p *cliParser, n, v string) error {
			if v == "" {
				return usageErrorf("missing directory after '%s'", n)
			}
			d := dst(p.cfg)
			*d = append(*d, v)
			return nil
		}
	}
	add(kJoinedOrSep, dirOption(func(c *Config) *[]string { return &c.IncludeDirs }), "-I")
	add(kValue, dirOption(func(c *Config) *[]string { return &c.IncludeDirs }), "--include-directory")
	add(kJoinedOrSep, dirOption(func(c *Config) *[]string { return &c.SystemDirs }), "-isystem")
	add(kJoinedOrSep, dirOption(func(c *Config) *[]string { return &c.QuoteDirs }), "-iquote")
	add(kJoinedOrSep, dirOption(func(c *Config) *[]string { return &c.AfterDirs }), "-idirafter")
	add(kSeparate, func(p *cliParser, n, v string) error {
		if v == "" {
			return usageErrorf("missing filename after '-include'")
		}
		p.cfg.ForcedIncludes = append(p.cfg.ForcedIncludes, v)
		return nil
	}, "-include")
	add(kJoinedOrSep, func(p *cliParser, n, v string) error {
		if v == "" {
			return usageErrorf("missing argument to '%s'", n)
		}
		p.inv.Link.Args = append(p.inv.Link.Args, n+v)
		p.inv.Link.Libraries = append(p.inv.Link.Libraries, n+v)
		return nil
	}, "-L", "-l")
	stdOption := func(p *cliParser, n, v string) error {
		s, err := ParseStandard(v)
		if err != nil {
			return rejectf("%v", err)
		}
		p.cfg.Std = s
		return nil
	}
	add(kJoined, stdOption, "-std=", "--std=")
	add(kFlag, func(p *cliParser, n, v string) error {
		return rejectf("'-ansi' selects C90, which is not supported (only C23)")
	}, "-ansi")
	add(kValue, func(p *cliParser, n, v string) error {
		if v == "" {
			return usageErrorf("-target requires an architecture")
		}
		arch, osName, err := ParseTarget(v)
		if err != nil {
			return rejectf("%v", err)
		}
		p.cfg.Arch, p.cfg.OS = arch, osName
		return nil
	}, "-target", "--target")
	add(kValue, func(p *cliParser, n, v string) error {
		switch v {
		case "c":
			p.cfg.ABI = ABIC
		case "go":
			p.cfg.ABI = ABIGo
		default:
			return usageErrorf("invalid ABI %q (expected c or go)", v)
		}
		return nil
	}, "-abi")
	add(kValue, func(p *cliParser, n, v string) error {
		if v == "" {
			return usageErrorf("%s requires a value", n)
		}
		switch n {
		case "-sysroot", "--sysroot":
			p.inv.Link.Sysroot, p.inv.Syso.Sysroot = v, v
		case "-ld":
			p.inv.Syso.Linker = v
		case "-linux-system-library":
			p.inv.Syso.SystemLibraries = append(p.inv.Syso.SystemLibraries, v)
		case "-cc":
			p.inv.Link.Driver = v
		case "-layout-c":
			p.inv.LayoutC = v
		case "-layout":
			check, err := parseLayoutSpec(v)
			if err != nil {
				return usageErrorf("%v", err)
			}
			p.inv.Layouts = append(p.inv.Layouts, check)
		case "--output":
			p.inv.Output = v
		}
		return nil
	}, "-sysroot", "--sysroot", "-ld", "-linux-system-library", "-cc", "-layout-c", "-layout", "--output")
	add(kFlag, func(p *cliParser, n, v string) error { p.inv.GoSystemStack = true; return nil }, "-go-system-stack")
	modes := map[string]Mode{"-emit-raw": ModeEmitRaw, "-emit-object": ModeEmitObject, "-emit-go-asm": ModeEmitGoAsm,
		"-emit-go-decl": ModeEmitGoDecl, "-emit-go-layout": ModeEmitGoLayout, "-emit-syso": ModeEmitSyso}
	for name, mode := range modes {
		name, mode := name, mode
		add(kFlag, func(p *cliParser, n, v string) error {
			if err := p.setMode(mode, name); err != nil {
				return err
			}
			switch mode {
			case ModeEmitGoAsm, ModeEmitGoDecl, ModeEmitGoLayout, ModeEmitSyso:
				pkg, err := p.next("%s requires a package name", name)
				if err != nil {
					return err
				}
				if pkg == "" || strings.HasPrefix(pkg, "-") {
					return usageErrorf("%s requires a package name", name)
				}
				p.inv.GoPackage = pkg
				if mode == ModeEmitSyso {
					dir, err := p.next("-emit-syso requires an output directory after the package name")
					if err != nil {
						return err
					}
					if dir == "" || strings.HasPrefix(dir, "-") {
						return usageErrorf("-emit-syso requires an output directory after the package name")
					}
					p.inv.Syso.Output, p.inv.Syso.Package = dir, pkg
				}
			}
			return nil
		}, name)
	}
	return o
}

func mOption(p *cliParser, n, v string) error {
	switch v {
	case "64":
		return nil
	case "32", "x32", "16":
		return rejectf("'-m%s' is not supported: nyancc generates 64-bit LP64 code only (use -target for another architecture)", v)
	}
	return unrecognized("-m" + v)
}

// fIgnored are -f options accepted with no effect (without the "-f").
var fIgnored = map[string]bool{}

// fIgnoredPrefix are "-fNAME=VALUE" options accepted with no effect.
var fIgnoredPrefix = []string{"visibility=", "lto=", "cf-protection=", "debug-prefix-map=", "stack-protector-", "max-errors=", "message-length=", "tls-model=", "stack-check="}

func init() {
	for _, n := range strings.Fields(`strict-aliasing wrapv common omit-frame-pointer pic PIC pie PIE
		stack-protector stack-protector-all stack-protector-strong stack-protector-explicit
		exceptions function-sections data-sections ident builtin
		plt semantic-interposition lto fat-lto-objects delete-null-pointer-checks math-errno fast-math
		inline inline-functions caret-diagnostics show-column stack-clash-protection cf-protection
		strict-overflow trapping-math keep-inline-functions merge-constants unroll-loops tree-vectorize
		pipe`) {
		fIgnored[n] = true
		fIgnored["no-"+n] = true
	}
	fIgnored["no-PIC"], fIgnored["no-PIE"] = true, true
}

func fOption(p *cliParser, n, v string) error {
	full := "-f" + v
	switch {
	case v == "ucontext-no-sigmask":
		p.cfg.UContextNoSigmask = true
	case v == "unwind-longjmp":
		p.cfg.UnwindLongjmp = true
	case v == "blunt-setjmp-memory":
		p.cfg.BluntSetjmpMemory = true
	case v == "asynchronous-unwind-tables", v == "unwind-tables":
		p.cfg.NoUnwindTables = false
	case v == "no-asynchronous-unwind-tables", v == "no-unwind-tables":
		p.cfg.NoUnwindTables = true
	case v == "diagnostics-color", v == "diagnostics-color=auto":
		p.cfg.Color = ColorAuto
	case v == "diagnostics-color=always":
		p.cfg.Color = ColorAlways
	case v == "diagnostics-color=never", v == "no-diagnostics-color", v == "no-color-diagnostics":
		p.cfg.Color = ColorNever
	case v == "color-diagnostics":
		p.cfg.Color = ColorAlways
	case strings.HasPrefix(v, "diagnostics-color="):
		return usageErrorf("argument to '-fdiagnostics-color=' should be 'auto', 'always' or 'never'")
	case strings.HasPrefix(v, "max-include-depth="), strings.HasPrefix(v, "max-source-bytes="):
		name, num, _ := strings.Cut(v, "=")
		x, err := strconv.ParseInt(num, 10, 64)
		if err != nil || x <= 0 {
			return usageErrorf("-f%s: %q is not a positive integer", name, num)
		}
		if name == "max-include-depth" {
			if x > 1<<20 {
				return usageErrorf("-fmax-include-depth=%d is too large", x)
			}
			p.cfg.Limits.MaxIncludeDepth = int(x)
		} else {
			p.cfg.Limits.MaxSourceBytes = x
		}
	case v == "signed-char" || v == "no-unsigned-char":
		p.cfg.Char = CharSigned
	case v == "unsigned-char" || v == "no-signed-char":
		p.cfg.Char = CharUnsigned
	case v == "trapv" || v == "openmp" || strings.HasPrefix(v, "sanitize") || strings.HasPrefix(v, "profile") || v == "short-enums" || v == "pack-struct" || strings.HasPrefix(v, "pack-struct="):
		return rejectf("'%s' is not supported", full)
	case fIgnored[v]:
	default:
		for _, pre := range fIgnoredPrefix {
			if strings.HasPrefix(v, pre) {
				return nil
			}
		}
		return unrecognized(full)
	}
	return nil
}

func wOption(p *cliParser, n, v string) error {
	w := &p.cfg.Warnings
	switch {
	case v == "error":
		w.Error = true
	case v == "no-error":
		w.Error = false
	case strings.HasPrefix(v, "error="):
		w.Options = append(w.Options, WarningOption{Kind: WarnError, Name: v[len("error="):]})
	case strings.HasPrefix(v, "no-error="):
		w.Options = append(w.Options, WarningOption{Kind: WarnNoError, Name: v[len("no-error="):]})
	case strings.HasPrefix(v, "no-"):
		w.Options = append(w.Options, WarningOption{Kind: WarnDisable, Name: v[3:]})
	case v == "pedantic":
		w.Pedantic = true
	case v == "":
	default:
		w.Options = append(w.Options, WarningOption{Kind: WarnEnable, Name: v})
	}
	return nil
}

var unsupportedInputExt = map[string]string{
	".o": "object file", ".obj": "object file", ".a": "archive", ".so": "shared library", ".s": "assembly file", ".S": "assembly file",
	".sx": "assembly file", ".cc": "C++ source", ".cpp": "C++ source", ".cxx": "C++ source", ".C": "C++ source", ".c++": "C++ source",
	".m": "Objective-C source", ".mm": "Objective-C++ source",
}

var errNoInput = errors.New("no input files")

// ParseArgs parses a gcc/clang style command line (without argv[0]; see
// docs/CLI.md for every option). Response files (@file) are expanded first.
// The driver is a thin layer over it: parse, then run the Invocation with the
// Config. Informational requests (--help, --version, -dumpmachine) return
// Invocation.Info set and need no input. Errors are *OptionError.
func ParseArgs(args []string) (*Config, *Invocation, error) {
	args, err := expandResponseFiles(args, 0)
	if err != nil {
		return nil, nil, err
	}
	p := &cliParser{cfg: &Config{}, inv: &Invocation{}, args: args}
	for p.i = 0; p.i < len(p.args); p.i++ {
		arg := p.args[p.i]
		if arg == "--" {
			if len(p.inv.Inputs) == 0 {
				// Like gcc: everything after "--" is an input file.
				p.inv.Inputs = append(p.inv.Inputs, p.args[p.i+1:]...)
			} else {
				p.inv.ProgramArgs = append([]string(nil), p.args[p.i+1:]...)
			}
			break
		}
		if arg == "-" || !strings.HasPrefix(arg, "-") {
			if err := p.input(arg); err != nil {
				return nil, nil, err
			}
			continue
		}
		if err := p.option(arg); err != nil {
			return nil, nil, err
		}
	}
	if err := p.finish(); err != nil {
		return nil, nil, err
	}
	return p.cfg, p.inv, nil
}

func (p *cliParser) input(arg string) error {
	if p.language != "c" {
		if kind, bad := unsupportedInputExt[filepath.Ext(arg)]; bad && arg != "-" {
			return rejectf("%s: %s inputs are not supported (nyancc compiles C sources; use -x c to force)", arg, kind)
		}
	}
	p.inv.Inputs = append(p.inv.Inputs, arg)
	return nil
}

func (p *cliParser) option(arg string) error {
	if o, ok := exactOptions[arg]; ok {
		switch o.kind {
		case kFlag:
			return o.handle(p, arg, "")
		case kSeparate, kValue, kJoinedOrSep:
			v, err := p.next("missing argument to '%s'", arg)
			if err != nil {
				if arg == "-o" {
					return usageErrorf("missing filename after '-o'")
				}
				if arg == "-target" || arg == "--target" {
					return usageErrorf("-target requires an architecture")
				}
				if arg == "-D" || arg == "-U" {
					return usageErrorf("%s requires a macro name", arg)
				}
				if arg == "-abi" {
					return usageErrorf("-abi requires c or go")
				}
				return err
			}
			return o.handle(p, arg, v)
		}
	}
	if i := strings.IndexByte(arg, '='); i > 0 {
		if o, ok := exactOptions[arg[:i]]; ok && o.kind == kValue {
			return o.handle(p, arg[:i], arg[i+1:])
		}
	}
	for _, o := range prefixOptions {
		if strings.HasPrefix(arg, o.name) {
			return o.handle(p, o.name, arg[len(o.name):])
		}
	}
	return unrecognized(arg)
}

// optionNames is every spelling, for "did you mean".
func optionNames() []string {
	var names []string
	for _, o := range options {
		if o.kind == kJoined || o.name == "-f" || o.name == "-W" || o.name == "-m" {
			continue
		}
		names = append(names, o.name)
	}
	for n := range fIgnored {
		names = append(names, "-f"+n)
	}
	names = append(names, "-ffreestanding", "-fhosted", "-fsyntax-only", "-funwind-longjmp", "-fblunt-setjmp-memory", "-fasynchronous-unwind-tables", "-fno-asynchronous-unwind-tables", "-funwind-tables", "-fno-unwind-tables", "-fucontext-no-sigmask", "-fsigned-char", "-funsigned-char",
		"-fdiagnostics-color=", "-fmax-include-depth=", "-std=c23", "-std=gnu23", "-Werror", "-Wall", "-Wextra", "-pedantic")
	sort.Strings(names)
	return names
}

func unrecognized(arg string) error {
	msg := fmt.Sprintf("unrecognized command-line option '%s'", arg)
	if s := suggest(arg); s != "" {
		msg += fmt.Sprintf("; did you mean '%s'?", s)
	}
	return &OptionError{Msg: msg, Status: 1}
}

func suggest(arg string) string {
	if len(arg) < 4 {
		return ""
	}
	best, bestD := "", 3
	for _, n := range optionNames() {
		if d := editDistance(arg, n); d < bestD {
			best, bestD = n, d
		}
	}
	return best
}

func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

func (p *cliParser) finish() error {
	cfg, inv := p.cfg, p.inv
	if inv.Info != InfoNone {
		return nil
	}
	if err := cfg.Validate(); err != nil {
		return usageErrorf("%v", err)
	}
	if len(inv.Inputs) == 0 {
		if inv.Verbose && len(p.args) == 1 {
			inv.Info = InfoVersion
			return nil
		}
		return usageErrorf("%v", errNoInput)
	}
	// Resolve the mode from -c and -o.
	explicit := inv.Mode != ModeRun
	emitting := inv.Mode >= ModeEmitRaw
	if p.cflag {
		switch {
		case emitting:
			return usageErrorf("-c and %s cannot be combined", p.emit)
		case !explicit:
			inv.Mode = ModeObject
		}
	}
	if inv.Output != "" {
		switch {
		case inv.Mode == ModeRun:
			inv.Mode = ModeLink
		case emitting:
			return usageErrorf("%s and -o cannot be combined", p.emit)
		}
	}
	if inv.Deps.Write && (inv.Mode == ModeRun || inv.Mode >= ModeEmitRaw) {
		return usageErrorf("-MD and -MMD need -c, -o, -E or -fsyntax-only")
	}
	if (inv.Deps.File != "" || len(inv.Deps.Targets) != 0 || inv.Deps.Phony) && !inv.Deps.Only && !inv.Deps.Write {
		return usageErrorf("-MF, -MT, -MQ and -MP need -M, -MM, -MD or -MMD")
	}
	if inv.Mode == ModeEmitRaw && !p.hostedSet {
		cfg.Freestanding = true
	}
	if len(inv.ProgramArgs) != 0 && inv.Mode != ModeRun {
		if inv.Mode == ModeEmitSyso {
			return usageErrorf("syso emission does not accept program arguments")
		}
		return usageErrorf("emission does not accept program arguments")
	}
	if inv.GoSystemStack && (inv.Mode != ModeEmitObject || cfg.ABI != ABIGo) {
		return usageErrorf("-go-system-stack requires -emit-object -abi go")
	}
	if inv.Mode == ModeEmitRaw && len(inv.Inputs) != 1 {
		return usageErrorf("raw emission requires one source file")
	}
	if inv.Mode == ModeObject && inv.Output != "" && len(inv.Inputs) > 1 {
		return usageErrorf("cannot specify '-o' with '-c' with multiple files")
	}
	if inv.Mode == ModeEmitGoLayout && len(inv.Layouts) == 0 {
		return usageErrorf("-emit-go-layout requires at least one -layout GoType=ctype")
	}
	if inv.Mode != ModeEmitGoLayout && (len(inv.Layouts) != 0 || inv.LayoutC != "") {
		return usageErrorf("-layout and -layout-c require -emit-go-layout")
	}
	if cfg.Arch != "" && inv.Mode == ModeRun {
		return usageErrorf("-target requires an emission option")
	}
	if inv.Mode != ModeEmitSyso && (inv.Syso.Linker != "" || len(inv.Syso.SystemLibraries) != 0) {
		return usageErrorf("-ld and -linux-system-library require -emit-syso")
	}
	linkish := inv.Mode == ModeLink || inv.Mode == ModeObject || inv.Mode == ModeSyntaxOnly || inv.Mode == ModePreprocess
	if inv.Link.Sysroot != "" && !linkish && inv.Mode != ModeEmitSyso {
		return usageErrorf("-sysroot requires -o or -emit-syso")
	}
	if inv.Mode == ModeLink && cfg.ABI != ABIC {
		return usageErrorf("native executable output requires the C ABI")
	}
	if inv.Mode == ModeEmitSyso && cfg.ABI != ABIC {
		return usageErrorf("syso output requires the C ABI for the native object")
	}
	if inv.Link.NoStdLib && !linkish {
		return usageErrorf("-nostdlib requires -o")
	}
	if !linkish && (inv.Link.Driver != "" || len(inv.Link.Args) != 0) {
		return usageErrorf("-cc, -L and -l require -o")
	}
	if inv.Mode != ModeLink {
		// Meaningless without a link; gcc ignores them with -c.
		inv.Link.Args, inv.Link.Libraries = nil, nil
	}
	return nil
}

// expandResponseFiles replaces each @file argument (before "--") by the
// arguments in the file, split as gcc does: white space separates, single or
// double quotes group, a backslash quotes the next character. A file that
// cannot be read leaves the argument as it is.
func expandResponseFiles(args []string, depth int) ([]string, error) {
	var out []string
	for i, a := range args {
		if a == "--" {
			return append(out, args[i:]...), nil
		}
		if len(a) < 2 || a[0] != '@' {
			out = append(out, a)
			continue
		}
		if depth >= 16 {
			return nil, usageErrorf("response files nested too deeply (%s)", a)
		}
		data, err := os.ReadFile(a[1:])
		if err != nil {
			out = append(out, a)
			continue
		}
		if len(data) > 8<<20 {
			return nil, usageErrorf("response file %s is too large", a[1:])
		}
		sub, err := expandResponseFiles(SplitResponseFile(string(data)), depth+1)
		if err != nil {
			return nil, err
		}
		out = append(out, sub...)
	}
	return out, nil
}

// SplitResponseFile splits the text of a response file into arguments.
func SplitResponseFile(text string) []string {
	var args []string
	var cur strings.Builder
	have := false
	var quote rune
	escaped := false
	for _, r := range text {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
		case r == '\\':
			escaped, have = true, true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, have = r, true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' || r == '\v':
			if have {
				args = append(args, cur.String())
				cur.Reset()
				have = false
			}
		default:
			cur.WriteRune(r)
			have = true
		}
	}
	if have {
		args = append(args, cur.String())
	}
	return args
}

// parseLayoutSpec reads "GoType=ctype[,cmember=GoField ...]".
func parseLayoutSpec(text string) (GoLayoutCheck, error) {
	parts := strings.Split(text, ",")
	goType, cType, ok := strings.Cut(parts[0], "=")
	if !ok || goType == "" || strings.TrimSpace(cType) == "" {
		return GoLayoutCheck{}, fmt.Errorf("-layout %q: want GoType=ctype[,cmember=GoField ...]", text)
	}
	check := GoLayoutCheck{GoType: goType, CType: strings.TrimSpace(cType)}
	for _, part := range parts[1:] {
		member, field, ok := strings.Cut(part, "=")
		if !ok || member == "" || field == "" {
			return check, fmt.Errorf("-layout %q: member mapping %q: want cmember=GoField", text, part)
		}
		if check.Fields == nil {
			check.Fields = make(map[string]string)
		}
		check.Fields[member] = field
	}
	return check, nil
}

// HostTriple is the GNU triple of the host, for -dumpmachine.
func HostTriple() string { return TripleOf(runtime.GOARCH) }
