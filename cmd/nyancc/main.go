// Command nyancc compiles C translation units and runs them in the current
// process or writes native or Go output.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/nyanjit/nyancc"
)

const usage = `Usage: nyancc [options] file.c ... [-- program-arg ...]   compile and run (JIT)
       nyancc -c [options] file.c ...                      write file.o for each input
       nyancc -o executable [options] file.c ...           compile and link a Linux executable
       nyancc -E | -fsyntax-only [options] file.c ...      preprocess / check only
       nyancc -emit-raw | -emit-object | -emit-go-asm PKG | -emit-go-decl PKG |
              -emit-go-layout PKG -layout ... | -emit-syso PKG DIR  [options] file.c ...

The command line follows gcc and clang. docs/CLI.md lists every option and says
which are honoured, accepted and ignored, or rejected. In short:
  -c -o FILE -E -fsyntax-only  -D -U -undef  -I -iquote -isystem -idirafter
  -nostdinc -include FILE  -std=c23|c2x|gnu23|gnu2x  -ffreestanding -fhosted
  -w -W<name> -Wno-<name> -Werror[=<name>] -pedantic  -O* -g* -m64 -march=*
  -fsigned-char -funsigned-char  -f(no-)strict-aliasing and the other -f options of docs/CLI.md  -MD -MMD -MF -MT
  -MQ -MP -M -MM  -target TRIPLE | --target=TRIPLE  -x c  -l -L -Wl,... -static
  -nostdlib -nostartfiles  @response-file  -v --version --help -dumpmachine
An input of - reads standard input. -- ends the options (with no input before it,
the rest are inputs; otherwise they are the program's arguments). Without -c, -o,
-E, -S or -emit-*, nyancc runs the program in this process instead of linking a.out.
Assembly output (-S), -m32, -shared and C standards before C23 are rejected.

Compile and run C source files. The first source path is passed as argv[0];
arguments following -- are passed to the C program. Quoted headers are searched
relative to the including file, then in -I directories, then standard headers.
Use -ffreestanding to select a freestanding translation environment. The
default is hosted, except -emit-raw defaults to freestanding.
When running freestanding sources, the driver calls an external _start when
present. It takes void or (int, char **) and returns int or void. An int supplies
the exit status and a void return exits with status zero. The driver also
accepts main when _start is absent.

-DNAME defines NAME as 1, -DNAME=VALUE as VALUE (empty allowed) and
-D'NAME(args)=VALUE' defines a function-like macro; -UNAME removes a
definition. "-D NAME" and "-U NAME" work too. They apply in command-line order
after the predefined macros and before the source, to every source file. The
standard predefined macros (__STDC_VERSION__, __FILE__ and the like) cannot be
defined or undefined. The target is described by predefined macros
(__linux__, __aarch64__, __x86_64__, __LP64__, __SIZEOF_INT__, __BYTE_ORDER__,
__CHAR_UNSIGNED__ and so on; docs/IMPLEMENTATION_DEFINED.md, "Predefined
macros"), also with -ffreestanding; -undef omits them.

Plain char is unsigned on arm64, riscv64 and ppc64le and signed on amd64, 386 and
loong64 (the psABI default, shown by __CHAR_UNSIGNED__). -fsigned-char and
-funsigned-char override it for the sources of this command; the last one wins.
The bundled library is not affected. Objects compiled with different settings
interoperate as with gcc (docs/IMPLEMENTATION_DEFINED.md, "Plain char").

<ucontext.h> saves and restores the signal mask on every context switch, as
POSIX says, which costs a system call each way. -fucontext-no-sigmask skips it
and leaves uc_sigmask unspecified.

-fblunt-setjmp-memory keeps every local and parameter of a function that calls
setjmp, getcontext or try in memory, as before the precise rule (the environment
variable NYANCC_BLUNT_SETJMP=1 does it for every function).

ELF objects (-c, -emit-object, -o and the Go system stack objects) carry call frame
information (.eh_frame) for every function nyancc generates machine code
for, so that _Unwind_Backtrace, backtrace(), gdb and perf unwind through
generated code; linked executables get .eh_frame_hdr. -fno-asynchronous-unwind-tables
(or -fno-unwind-tables) leaves the section out; -fasynchronous-unwind-tables and
-funwind-tables turn it on again (the default; the last one wins). The tables
are exact at every instruction, so the four spellings mean the same
(docs/IMPLEMENTATION_DEFINED.md, ".eh_frame"). -emit-go-asm and -emit-raw have
none: the Go runtime unwinds Go assembly with its own tables.

-funwind-longjmp makes longjmp, _longjmp and siglongjmp run the clean-ups,
defer bodies and VLA releases of the scopes they skip, innermost first (the
default stops the program naming them). A boundary with scopes in between
(a callback, a Go entry) still stops it. Do not link objects made with and
without it.

With -o, compile and link a Linux C ABI executable. Use -cc to select the
system compiler driver, -sysroot to select its target sysroot, and -L and -l
to add library search directories and libraries. With -nostdlib, link a static
executable without default libraries or startup files. Define _start(void) or
_start(int, char **) returning int or void. Nyancc initializes the initial
thread's thread-local storage before calling _start. Use -ffreestanding to
select a freestanding translation environment for the sources.

With -emit-raw, write machine code for one self-contained leaf function to
standard output. The function must compile without stack or workspace storage.
The default target is the host architecture.

With -emit-object, link source files into one relocatable object on standard
output. The default target is the host architecture. With -abi go,
-go-system-stack generates entries for callers already running on the
native/system stack. It selects extern "Go" definitions, or all external
definitions if none are marked. Use -emit-go-asm or -emit-syso for wrappers
callable from ordinary Go code.

With -emit-go-asm or -emit-go-decl, write Go assembly or Go declarations
for the extern "Go" definitions in the linked source files to standard output.
On Linux, entries that need native calls, stack arguments, by-value structs,
complex or bit-precise values, or variadic arguments use PureGo.

With -emit-go-layout, write a Go file to standard output whose compile-time
assertions fail "go build" unless each hand-written Go type named by -layout
has the size, alignment and field offsets of its C record ("struct tag",
"union tag" or a typedef name). A "cmember=GoField" entry renames a member;
for a union or a record with bit-fields or anonymous members only the listed
members are checked. -layout-c writes the matching _Static_assert header.

With -emit-syso, use Bao to write a Go package with .syso files for Linux
amd64 or arm64 to a new directory. The object uses the C ABI, and functions
declared extern "Go" get typed Go wrappers. Build Go consumers with
CGO_ENABLED=0 and PureGo available, or use -ldflags=-linkmode=internal
with CGO_ENABLED=1. Cross-target emission requires a target glibc sysroot.
Use -ld to select the linker and
-linux-system-library to add system libraries from the target sysroot.
`

// options is the parsed command line: the library's Config and Invocation,
// plus the fields the link step reads (executable.go).
type options struct {
	cfg *nyancc.Config
	inv *nyancc.Invocation

	sources    []string
	target     string
	executable executableOptions
}

func parseArgs(args []string) (options, error) {
	cfg, inv, err := nyancc.ParseArgs(args)
	if err != nil {
		return options{}, err
	}
	return options{cfg: cfg, inv: inv, sources: inv.Inputs, target: cfg.Arch, executable: executableOptions{
		path: inv.Output, driver: inv.Link.Driver, sysroot: inv.Link.Sysroot, libraries: inv.Link.Args, nostdlib: inv.Link.NoStdLib,
	}}, nil
}

// includeFS is the library's search filesystem.
type includeFS = nyancc.IncludeFS

// stdin is where "-" is read from.
var stdin io.Reader = os.Stdin

func readSource(path string, limit int64) ([]byte, error) {
	var r io.Reader = stdin
	name := "<stdin>"
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		r, name = f, path
	}
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		if limit >= 1<<20 {
			return nil, fmt.Errorf("%s: source file is larger than %d MiB", name, limit>>20)
		}
		return nil, fmt.Errorf("%s: source file is larger than %d bytes", name, limit)
	}
	return data, nil
}

// writeOutput writes to the named file, or to stdout for "" and "-".
func writeOutput(path string, stdout io.Writer, data []byte) error {
	if path == "" || path == "-" {
		_, err := stdout.Write(data)
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func run(args []string, stdout, stderr io.Writer) int {
	o, err := parseArgs(args)
	if err != nil {
		var oe *nyancc.OptionError
		status := 2
		if errors.As(err, &oe) {
			status = oe.Status
		}
		fmt.Fprintf(stderr, "nyancc: error: %v\n", err)
		if status == 2 {
			fmt.Fprintln(stderr, "Try 'nyancc --help' for more information.")
		}
		return status
	}
	cfg, inv := o.cfg, o.inv
	switch inv.Info {
	case nyancc.InfoHelp:
		fmt.Fprint(stdout, usage)
		return 0
	case nyancc.InfoVersion:
		fmt.Fprintln(stdout, nyancc.Version)
		return 0
	case nyancc.InfoDumpMachine:
		fmt.Fprintln(stdout, nyancc.TripleOf(cfg.Arch))
		return 0
	case nyancc.InfoDumpVersion:
		fmt.Fprintln(stdout, "23")
		return 0
	}
	if inv.Verbose {
		fmt.Fprintln(stderr, nyancc.Version)
	}
	sink := cfg.NewWarningSink(stderr)
	units := make([]nyancc.TranslationUnit, 0, len(o.sources))
	searches := make([]*nyancc.UnitSearch, 0, len(o.sources))
	includes := make([][]string, len(o.sources))
	wantDeps := inv.Deps.Only || inv.Deps.Write
	for i, source := range o.sources {
		data, err := readSource(source, cfg.SourceLimit())
		if err != nil {
			fmt.Fprintf(stderr, "nyancc: %v\n", err)
			return 1
		}
		opts, search := cfg.UnitOptions(source, sink.Warn)
		if wantDeps {
			i := i
			opts.IncludeObserver = func(path string) { includes[i] = append(includes[i], path) }
		}
		searches = append(searches, search)
		units = append(units, nyancc.TranslationUnit{Source: string(data), Options: opts})
	}
	target := cfg.TargetSpec()
	flavor := cfg.ABI.Flavor()
	// A warning promoted to an error by -Werror fails the command, as in gcc,
	// before any output is written.
	promoted := func() bool {
		if n := sink.Errors(); n != 0 {
			fmt.Fprintf(stderr, "nyancc: %d warning(s) treated as errors\n", n)
			return true
		}
		return false
	}
	fail := func(err error) int {
		fmt.Fprintf(stderr, "nyancc: %v\n", err)
		return 1
	}
	writeDeps := func(i int, file string) error {
		return writeOutput(file, stdout, []byte(dependencyRule(inv, o.sources[i], searches[i], includes[i])))
	}

	switch inv.Mode {
	case nyancc.ModeEmitSyso:
		if err := nyancc.EmitSysoPackageUnits(context.Background(), units, target, inv.Syso); err != nil {
			return fail(err)
		}
		if promoted() {
			return 1
		}
		return 0
	case nyancc.ModeEmitGoLayout:
		goSource, cSkeleton, err := nyancc.EmitGoLayoutCheck(units, target, inv.GoPackage, inv.Layouts)
		if err == nil && inv.LayoutC != "" {
			err = os.WriteFile(inv.LayoutC, []byte(cSkeleton), 0o644)
		}
		if err == nil {
			_, err = io.WriteString(stdout, goSource)
		}
		if err != nil {
			return fail(err)
		}
		return 0
	case nyancc.ModeLink:
		if err := linkExecutable(units, o, stderr); err != nil {
			return fail(err)
		}
		if promoted() {
			os.Remove(o.executable.path)
			return 1
		}
		if inv.Deps.Write {
			for i := range o.sources {
				if err := writeDeps(i, inv.DepFile(o.sources[i])); err != nil {
					return fail(err)
				}
			}
		}
		return 0
	case nyancc.ModePreprocess:
		var all strings.Builder
		for i, unit := range units {
			text, err := nyancc.Preprocess(unit.Source, unit.Options, target)
			if err != nil {
				return fail(fmt.Errorf("%s: %w", o.sources[i], err))
			}
			if inv.Deps.Only {
				all.WriteString(dependencyRule(inv, o.sources[i], searches[i], includes[i]))
			} else {
				all.WriteString(text)
			}
		}
		if promoted() {
			return 1
		}
		if err := writeOutput(inv.Output, stdout, []byte(all.String())); err != nil {
			return fail(err)
		}
		return 0
	case nyancc.ModeSyntaxOnly, nyancc.ModeObject:
		for i := range units {
			code, err := nyancc.EmitObjectUnits(units[i:i+1], target, flavor)
			if err != nil {
				return fail(fmt.Errorf("%s: %w", o.sources[i], err))
			}
			if promoted() {
				return 1
			}
			if inv.Mode == nyancc.ModeObject {
				if err := writeOutput(inv.ObjectPath(o.sources[i]), stdout, code); err != nil {
					return fail(err)
				}
			}
			if inv.Deps.Write {
				if err := writeDeps(i, inv.DepFile(o.sources[i])); err != nil {
					return fail(err)
				}
			}
		}
		return 0
	case nyancc.ModeEmitRaw, nyancc.ModeEmitObject, nyancc.ModeEmitGoAsm, nyancc.ModeEmitGoDecl:
		unit := units[0]
		var code []byte
		var err error
		switch inv.Mode {
		case nyancc.ModeEmitRaw:
			code, err = nyancc.EmitSource(unit.Source, unit.Options, target, flavor)
		case nyancc.ModeEmitObject:
			if inv.GoSystemStack {
				code, err = nyancc.EmitGoSystemStackObjectUnits(units, target)
			} else {
				code, err = nyancc.EmitObjectUnits(units, target, flavor)
			}
		case nyancc.ModeEmitGoAsm, nyancc.ModeEmitGoDecl:
			var decl, asm string
			decl, asm, err = nyancc.EmitGoAssemblyPackageUnits(units, target, inv.GoPackage, nil)
			if inv.Mode == nyancc.ModeEmitGoAsm {
				code = []byte(asm)
			} else {
				code = []byte(decl)
			}
		}
		if err == nil && promoted() {
			return 1
		}
		if err == nil {
			_, err = stdout.Write(code)
		}
		if err != nil {
			if len(o.sources) == 1 {
				fmt.Fprintf(stderr, "nyancc: %s: %v\n", o.sources[0], err)
			} else {
				fmt.Fprintf(stderr, "nyancc: %v\n", err)
			}
			return 1
		}
		return 0
	}
	program, err := nyancc.CompileProgram(units, target, flavor)
	if err != nil {
		return fail(err)
	}
	defer program.Close()
	if promoted() {
		return 1
	}
	programArgs := append([]string{o.sources[0]}, inv.ProgramArgs...)
	if cfg.Freestanding && program.HasFreestandingEntry() {
		status, err := program.RunFreestanding(programArgs)
		if err != nil {
			return fail(err)
		}
		return status
	}
	if err := program.RunMain(programArgs); err != nil {
		return fail(err)
	}
	return 0
}

// dependencyRule formats the Makefile rule of -M, -MM, -MD and -MMD.
func dependencyRule(inv *nyancc.Invocation, source string, search *nyancc.UnitSearch, included []string) string {
	target := replaceObject(inv, source)
	targets := []string{target}
	if len(inv.Deps.Targets) != 0 {
		targets = nil
		for i, t := range inv.Deps.Targets {
			if inv.Deps.Quoted[i] {
				t = escapeMake(t)
			}
			targets = append(targets, t)
		}
	}
	seen := map[string]bool{source: true}
	deps := []string{}
	if source != "-" {
		deps = append(deps, source)
	}
	for _, v := range included {
		real, system := search.Real(v)
		if real == "" || seen[real] || system && inv.Deps.NoSystem {
			continue
		}
		seen[real] = true
		deps = append(deps, real)
	}
	var b strings.Builder
	b.WriteString(strings.Join(targets, " ") + ":")
	for _, d := range deps {
		b.WriteString(" \\\n " + escapeMake(d))
	}
	b.WriteByte('\n')
	if inv.Deps.Phony {
		for _, d := range deps[min(1, len(deps)):] {
			b.WriteString("\n" + escapeMake(d) + ":\n")
		}
	}
	return b.String()
}

func replaceObject(inv *nyancc.Invocation, source string) string {
	if inv.Mode == nyancc.ModeObject && inv.Output != "" && inv.Output != "-" {
		return inv.Output
	}
	base := filepath.Base(source)
	if source == "-" {
		base = "stdin"
	}
	return strings.TrimSuffix(base, filepath.Ext(base)) + ".o"
}

func escapeMake(s string) string {
	s = strings.ReplaceAll(s, "$", "$$")
	for _, c := range []string{"#", " "} {
		s = strings.ReplaceAll(s, c, "\\"+c)
	}
	return s
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }
