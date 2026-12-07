package nyancc

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/frontend/cparse"
	"github.com/nyanjit/nyancc/frontend/ctypes"
)

// Standard is a language standard selected with -std.
type Standard int

const (
	// StdC23 is ISO C23 (N3220): -std=c23, c2x, iso9899:2024.
	StdC23 Standard = iota
	// StdGNU23 is -std=gnu23 or gnu2x. It enables the GNU extensions the
	// frontend implements (SourceOptions.GNU); strict C23 rejects them.
	StdGNU23
)

func (s Standard) String() string {
	if s == StdGNU23 {
		return "gnu23"
	}
	return "c23"
}

// ParseStandard accepts the -std= spellings the frontend can honour. Older
// standards are rejected rather than pretended: the frontend implements C23
// only (keywords such as bool, true, nullptr and constexpr, no implicit int).
func ParseStandard(name string) (Standard, error) {
	switch name {
	case "c23", "c2x", "iso9899:2024":
		return StdC23, nil
	case "gnu23", "gnu2x":
		return StdGNU23, nil
	}
	switch name {
	case "c89", "c90", "c99", "c11", "c17", "c18", "gnu89", "gnu90", "gnu99", "gnu11", "gnu17", "gnu18",
		"iso9899:1990", "iso9899:199409", "iso9899:1999", "iso9899:2011", "iso9899:2017", "iso9899:2018", "c2y", "gnu2y":
		return 0, fmt.Errorf("language standard '-std=%s' is not supported (only C23 is implemented: -std=c23, c2x, gnu23, gnu2x)", name)
	}
	return 0, fmt.Errorf("unrecognized language standard '-std=%s' (only C23 is implemented: -std=c23, c2x, gnu23, gnu2x)", name)
}

// EntryABI is the calling convention of the generated entry points.
type EntryABI int

const (
	ABIC EntryABI = iota
	ABIGo
)

func (a EntryABI) String() string {
	if a == ABIGo {
		return "go"
	}
	return "c"
}

// Flavor returns the backend's name for the convention.
func (a EntryABI) Flavor() abi.Flavor {
	if a == ABIGo {
		return abi.Go
	}
	return abi.C
}

// ColorMode is the -fdiagnostics-color= setting. Nyancc diagnostics are plain
// text in every mode; the setting is recorded so a front end embedding the
// library can honour it.
type ColorMode int

const (
	ColorAuto ColorMode = iota
	ColorAlways
	ColorNever
)

func (m ColorMode) String() string {
	return [...]string{"auto", "always", "never"}[m]
}

// Limits bounds the work done for one translation unit. Zero selects the
// default.
type Limits struct {
	// MaxSourceBytes bounds a source file read by the driver (default 256 MiB).
	MaxSourceBytes int64
	// MaxIncludeDepth is -fmax-include-depth (default 100).
	MaxIncludeDepth int
}

// The warning policy lives in cparse (the front end applies it to the
// diagnostics it produces); the root re-exports it unchanged.
type (
	WarningKind   = cparse.WarningKind
	WarningOption = cparse.WarningOption
	WarningPolicy = cparse.WarningPolicy
)

const (
	WarnEnable  = cparse.WarnEnable
	WarnDisable = cparse.WarnDisable
	WarnError   = cparse.WarnError
	WarnNoError = cparse.WarnNoError

	WarnCpp                   = cparse.WarnCpp
	WarnDeprecated            = cparse.WarnDeprecated
	WarnUnusedResult          = cparse.WarnUnusedResult
	WarnBackslashNewlineEOF   = cparse.WarnBackslashNewlineEOF
	WarnPragmas               = cparse.WarnPragmas
	WarnNyanccExtension       = cparse.WarnNyanccExtension
	WarnTryUnreachable        = cparse.WarnTryUnreachable
	WarnFunctionPointerToVoid = cparse.WarnFunctionPointerToVoid
)

// WarningNames returns the warning names the options -W<name>, -Wno-<name> and
// -Werror=<name> act on.
func WarningNames() []string { return cparse.WarningNames() }

// ClassifyWarning returns the stable name of a formatted warning message, or
// "other" for one that has none.
func ClassifyWarning(message string) string { return cparse.ClassifyWarning(message) }

// WarningSink writes warnings that the policy lets through and counts those
// that became errors. The compilation itself is not stopped: the caller checks
// Errors() afterwards and fails without producing output, as gcc does.
type WarningSink struct {
	mu     sync.Mutex
	w      io.Writer
	policy WarningPolicy
	errors int
}

// NewWarningSink returns a sink writing to w (nil: os.Stderr).
func (c *Config) NewWarningSink(w io.Writer) *WarningSink {
	if w == nil {
		w = os.Stderr
	}
	return &WarningSink{w: w, policy: c.Warnings}
}

// Warn is a SourceOptions.Warning callback.
func (s *WarningSink) Warn(message string) {
	name := ClassifyWarning(message)
	report, asError := s.policy.Decide(name)
	if !report {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if asError {
		s.errors++
		message = strings.Replace(message, "warning: ", "error: ", 1) + " [-Werror=" + name + "]"
	}
	fmt.Fprintln(s.w, message)
}

// Errors reports how many warnings were promoted to errors.
func (s *WarningSink) Errors() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.errors
}

// CharSigning selects the signedness of plain char (Config.Char).
type CharSigning = ctypes.CharSigning

const (
	// CharDefault keeps the architecture's psABI default.
	CharDefault = ctypes.CharDefault
	// CharSigned is -fsigned-char.
	CharSigned = ctypes.CharSigned
	// CharUnsigned is -funsigned-char.
	CharUnsigned = ctypes.CharUnsigned
)

// Config is the single source of truth for how a translation unit is
// compiled: target, language, environment, macros, include search, features,
// warning policy, diagnostics and limits. The command line (ParseArgs) fills
// it, an embedding program fills it directly, and SourceOptions are derived
// from it per unit. It carries nothing about what to do with the result
// (run, link, emit) or where to put it; that is Invocation.
//
// The front end's own configuration is cparse.Config (docs/FRONTEND-API.md);
// Frontend returns it for a Config, and the driver-only fields of this struct
// have no counterpart there. The zero
// value is a valid configuration: host target, C23, hosted, C ABI, no extra
// options.
type Config struct {
	// Arch is the target architecture: amd64, arm64, riscv64, loong64,
	// ppc64le (386 is recognised but rejected by the backend). Empty is the
	// host. ParseArgs maps GNU triples (aarch64-linux-gnu) onto these names.
	Arch string
	// OS is the target operating system: "" or "linux", the only one.
	OS string
	// Std is the language standard.
	Std Standard
	// Freestanding selects a freestanding translation environment
	// (__STDC_HOSTED__ 0): -ffreestanding. -fhosted clears it.
	Freestanding bool
	// ABI is the entry calling convention (-abi c|go).
	ABI EntryABI

	// Macros are -D and -U in command-line order; NoPlatformMacros is -undef.
	Macros           []MacroOption
	NoPlatformMacros bool

	// Include search. Quoted includes search the including file's directory,
	// QuoteDirs (-iquote), IncludeDirs (-I), SystemDirs (-isystem), the nyancc
	// standard headers (unless NoStdInc), then AfterDirs (-idirafter).
	// Angle-bracket includes skip the first two. ForcedIncludes is -include.
	IncludeDirs, QuoteDirs, SystemDirs, AfterDirs []string
	NoStdInc                                      bool
	ForcedIncludes                                []string

	// Char is the signedness of plain char: -fsigned-char and
	// -funsigned-char, the last one on the command line wins. CharDefault
	// keeps the architecture's psABI default (unsigned on arm64, riscv64 and
	// ppc64le, signed on amd64, 386 and loong64). Bundled library units are
	// always compiled with the default.
	Char CharSigning

	// Feature flags.
	UContextNoSigmask bool // -fucontext-no-sigmask
	UnwindLongjmp     bool // -funwind-longjmp
	BluntSetjmpMemory bool // -fblunt-setjmp-memory
	// NoUnwindTables is -fno-asynchronous-unwind-tables (or -fno-unwind-tables,
	// the last of the four -f[no-][asynchronous-]unwind-tables options on the
	// command line wins): ELF objects get no .eh_frame section.
	NoUnwindTables bool

	Warnings WarningPolicy
	// Color is -fdiagnostics-color=. Diagnostics are never colored today.
	Color  ColorMode
	Limits Limits
}

// Validate checks the combinations the frontend cannot honour.
func (c *Config) Validate() error {
	if c.OS != "" && c.OS != "linux" {
		return fmt.Errorf("unsupported target operating system %q (only linux)", c.OS)
	}
	if c.Std != StdC23 && c.Std != StdGNU23 {
		return fmt.Errorf("unsupported language standard %d", int(c.Std))
	}
	if c.ABI != ABIC && c.ABI != ABIGo {
		return fmt.Errorf("invalid ABI %d", int(c.ABI))
	}
	if c.Limits.MaxSourceBytes < 0 || c.Limits.MaxIncludeDepth < 0 {
		return fmt.Errorf("negative limit")
	}
	return nil
}

// TargetSpec returns the backend target for the configuration.
func (c *Config) TargetSpec() compile.TargetSpec {
	return compile.TargetSpec{Architecture: c.Arch}
}

// Apply fills the options that come from the configuration: the translation
// environment, macros, include policy, feature flags and limits. It does not
// touch Name, IncludeFS, IncludePaths or Warning, which depend on where the
// source and the headers live; an embedder with a virtual filesystem sets
// those itself. QuoteIncludePaths is set by UnitOptions only.
func (c *Config) Apply(o *SourceOptions) {
	o.Hosted = !c.Freestanding
	o.GNU = c.Std == StdGNU23
	o.Macros = append([]MacroOption(nil), c.Macros...)
	o.NoPlatformMacros = c.NoPlatformMacros
	o.PlainChar = c.Char
	o.UContextNoSigmask = c.UContextNoSigmask
	o.UnwindLongjmp = c.UnwindLongjmp
	o.BluntReturnsTwiceMemory = c.BluntSetjmpMemory
	o.NoUnwindTables = c.NoUnwindTables
	o.MaxIncludeDepth = c.Limits.MaxIncludeDepth
}

// IncludeFS gives each search directory a distinct virtual prefix, so that
// nested quoted includes stay relative to the directory a header was found in.
type IncludeFS map[string]fs.FS

func (roots IncludeFS) resolve(op, name string) (fs.FS, string, error) {
	if !fs.ValidPath(name) {
		return nil, "", &fs.PathError{Op: op, Path: name, Err: fs.ErrInvalid}
	}
	root, rest, ok := strings.Cut(name, "/")
	if !ok {
		return nil, "", &fs.PathError{Op: op, Path: name, Err: fs.ErrNotExist}
	}
	if f, ok := roots[root]; ok {
		return f, rest, nil
	}
	return nil, "", &fs.PathError{Op: op, Path: name, Err: fs.ErrNotExist}
}

// Open implements fs.FS.
func (roots IncludeFS) Open(name string) (fs.File, error) {
	f, rest, err := roots.resolve("open", name)
	if err != nil {
		return nil, err
	}
	return f.Open(rest)
}

// Stat lets the preprocessor inspect a file without opening it; opening a
// FIFO would block forever.
func (roots IncludeFS) Stat(name string) (fs.FileInfo, error) {
	f, rest, err := roots.resolve("stat", name)
	if err != nil {
		return nil, err
	}
	return fs.Stat(f, rest)
}

// UnitSearch is the include environment UnitOptions built for one unit. Real
// maps a search-filesystem path (as given to SourceOptions.IncludeObserver)
// back to a path on disk, or "" for a file that is not on disk (the embedded
// nyancc headers).
type UnitSearch struct {
	roots  map[string]string
	system map[string]bool
}

// Real maps a virtual include path to a disk path; system says the file was
// found in a system directory (-isystem, -idirafter).
func (u *UnitSearch) Real(virtual string) (real string, system bool) {
	root, rest, ok := strings.Cut(virtual, "/")
	if !ok {
		return "", false
	}
	dir, ok := u.roots[root]
	if !ok {
		return "", false
	}
	return filepath.Join(dir, filepath.FromSlash(rest)), u.system[root]
}

// UnitOptions derives the options for one source file on disk: Apply, plus a
// search filesystem over the real directories (the source's directory first,
// then the configured ones; see Config for the order), the source name
// ("source/<base>" and "source/<stdin>" for standard input, "-") and the
// warning callback. It also returns the mapping needed for -M output.
func (c *Config) UnitOptions(sourcePath string, warn func(string)) (SourceOptions, *UnitSearch) {
	var o SourceOptions
	c.Apply(&o)
	roots := IncludeFS{"standard": StandardHeaders()}
	real, system := map[string]string{}, map[string]bool{}
	dir, base := filepath.Dir(sourcePath), filepath.Base(sourcePath)
	if sourcePath == "-" {
		dir, base = ".", "<stdin>"
	}
	roots["source"] = os.DirFS(dir)
	real["source"] = dir
	n := 0
	add := func(dirs []string, sys bool) []string {
		var names []string
		for _, d := range dirs {
			key := fmt.Sprintf("include%d", n)
			n++
			system[key] = sys
			roots[key] = os.DirFS(d)
			real[key] = d
			names = append(names, key)
		}
		return names
	}
	quote := add(c.QuoteDirs, false)
	paths := add(c.IncludeDirs, false)
	paths = append(paths, add(c.SystemDirs, true)...)
	if !c.NoStdInc {
		paths = append(paths, "standard")
	}
	paths = append(paths, add(c.AfterDirs, true)...)
	for i, f := range c.ForcedIncludes {
		key := fmt.Sprintf("forced%d", i)
		fd, fb := filepath.Dir(f), filepath.Base(f)
		roots[key] = os.DirFS(fd)
		real[key] = fd
		o.ForcedIncludes = append(o.ForcedIncludes, key+"/"+fb)
	}
	if !c.NoStdInc {
		o.BundledIncludePath = "standard"
	}
	o.SystemIncludePaths = nil
	for _, key := range paths {
		if key == "standard" || system[key] {
			o.SystemIncludePaths = append(o.SystemIncludePaths, key)
		}
	}
	o.Name = "source/" + base
	o.IncludeFS = roots
	o.IncludePaths = paths
	o.QuoteIncludePaths = quote
	o.Warning = warn
	return o, &UnitSearch{roots: real, system: system}
}

// UnitFS builds a translation unit from the file name of fsys (a slash-
// separated fs.FS path: os.DirFS, embed.FS, fstest.MapFS, a zip). It is the
// file-system twin of UnitOptions: Apply, the source name ("source/<base>"),
// and the include search of UnitOptions (the configured directories on disk,
// then the bundled headers), except that the directory of the source is the
// directory of name inside fsys, so quoted includes of the main file are found
// there. A file that cannot be read, or is larger than SourceLimit, is an
// error.
func (c *Config) UnitFS(fsys fs.FS, name string, warn func(string)) (TranslationUnit, error) {
	if fsys == nil {
		return TranslationUnit{}, fmt.Errorf("nil file system")
	}
	f, err := fsys.Open(name)
	if err != nil {
		return TranslationUnit{}, err
	}
	defer f.Close()
	limit := c.SourceLimit()
	src, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return TranslationUnit{}, &fs.PathError{Op: "read", Path: name, Err: err}
	}
	if int64(len(src)) > limit {
		return TranslationUnit{}, fmt.Errorf("%s is larger than %d bytes", name, limit)
	}
	options, _ := c.UnitOptions(path.Base(name), warn)
	dir := fsys
	if d := path.Dir(name); d != "." {
		if dir, err = fs.Sub(fsys, d); err != nil {
			return TranslationUnit{}, err
		}
	}
	options.IncludeFS.(IncludeFS)["source"] = dir
	return TranslationUnit{Source: string(src), Options: options}, nil
}

// DefaultMaxSourceBytes is the default for Limits.MaxSourceBytes.
const DefaultMaxSourceBytes = 256 << 20

// SourceLimit returns the effective source size limit.
func (c *Config) SourceLimit() int64 {
	if c.Limits.MaxSourceBytes > 0 {
		return c.Limits.MaxSourceBytes
	}
	return DefaultMaxSourceBytes
}

// canonicalArch maps an architecture or the architecture part of a GNU triple
// onto the backend's names.
func canonicalArch(name string) (string, bool) {
	switch name {
	case "arm64", "aarch64", "aarch64_be", "armv8", "arm64e":
		return "arm64", name != "aarch64_be"
	case "amd64", "x86_64", "x86-64", "x86_64h":
		return "amd64", true
	case "386", "i386", "i486", "i586", "i686":
		return "386", true
	case "riscv64":
		return "riscv64", true
	case "loong64", "loongarch64":
		return "loong64", true
	case "ppc64le", "powerpc64le":
		return "ppc64le", true
	}
	return "", false
}

// ParseTarget turns a -target/--target value into an architecture and OS. A
// bare architecture name (arm64, amd64, ...) is accepted as before; a GNU
// triple (arch-vendor-os[-env]) must name a known architecture and Linux (or
// no OS, or "none" for bare metal with freestanding output). Names that are
// neither are returned unchanged so the backend reports them.
func ParseTarget(value string) (arch, osName string, err error) {
	if !strings.Contains(value, "-") {
		if a, ok := canonicalArch(value); ok {
			return a, "", nil
		}
		return value, "", nil
	}
	parts := strings.Split(value, "-")
	a, ok := canonicalArch(parts[0])
	if !ok {
		return "", "", fmt.Errorf("unsupported target architecture %q in %q", parts[0], value)
	}
	for _, p := range parts[1:] {
		if strings.HasPrefix(p, "linux") {
			return a, "linux", nil
		}
	}
	for _, p := range parts[1:] {
		switch p {
		case "unknown", "pc", "none", "gnu", "musl", "elf", "":
		default:
			if !strings.HasPrefix(p, "gnu") && !strings.HasPrefix(p, "musl") {
				return "", "", fmt.Errorf("unsupported target operating system %q in %q (only Linux)", p, value)
			}
		}
	}
	return a, "", nil
}

// TripleOf returns the GNU triple for an architecture ("" is the host).
func TripleOf(arch string) string {
	if arch == "" {
		arch = runtime.GOARCH
	}
	switch arch {
	case "arm64":
		return "aarch64-linux-gnu"
	case "amd64":
		return "x86_64-linux-gnu"
	case "386":
		return "i686-linux-gnu"
	case "loong64":
		return "loongarch64-linux-gnu"
	case "ppc64le":
		return "powerpc64le-linux-gnu"
	}
	return arch + "-linux-gnu"
}

// Args returns an argument vector that ParseArgs turns back into an equal
// Config. It is canonical, not the original spelling.
func (c *Config) Args() []string {
	var a []string
	if c.OS == "linux" {
		a = append(a, "-target", TripleOf(c.Arch))
	} else if c.Arch != "" {
		a = append(a, "-target", c.Arch)
	}
	if c.Std != StdC23 {
		a = append(a, "-std="+c.Std.String())
	}
	if c.Freestanding {
		a = append(a, "-ffreestanding")
	}
	if c.ABI != ABIC {
		a = append(a, "-abi", c.ABI.String())
	}
	if c.NoPlatformMacros {
		a = append(a, "-undef")
	}
	for _, m := range c.Macros {
		if m.Undefine {
			a = append(a, "-U"+m.Text)
		} else {
			a = append(a, "-D"+m.Text)
		}
	}
	for _, g := range []struct {
		flag string
		dirs []string
	}{{"-iquote", c.QuoteDirs}, {"-I", c.IncludeDirs}, {"-isystem", c.SystemDirs}, {"-idirafter", c.AfterDirs}, {"-include", c.ForcedIncludes}} {
		for _, d := range g.dirs {
			a = append(a, g.flag, d)
		}
	}
	if c.NoStdInc {
		a = append(a, "-nostdinc")
	}
	switch c.Char {
	case CharSigned:
		a = append(a, "-fsigned-char")
	case CharUnsigned:
		a = append(a, "-funsigned-char")
	}
	for _, f := range []struct {
		on   bool
		flag string
	}{{c.UContextNoSigmask, "-fucontext-no-sigmask"}, {c.UnwindLongjmp, "-funwind-longjmp"}, {c.BluntSetjmpMemory, "-fblunt-setjmp-memory"}, {c.NoUnwindTables, "-fno-asynchronous-unwind-tables"}} {
		if f.on {
			a = append(a, f.flag)
		}
	}
	w := c.Warnings
	if w.Suppress {
		a = append(a, "-w")
	}
	if w.Error {
		a = append(a, "-Werror")
	}
	if w.Pedantic {
		a = append(a, "-pedantic")
	}
	if w.PedanticErrors {
		a = append(a, "-pedantic-errors")
	}
	for _, o := range w.Options {
		a = append(a, [...]string{"-W", "-Wno-", "-Werror=", "-Wno-error="}[o.Kind]+o.Name)
	}
	if c.Color != ColorAuto {
		a = append(a, "-fdiagnostics-color="+c.Color.String())
	}
	if c.Limits.MaxSourceBytes != 0 {
		a = append(a, "-fmax-source-bytes="+strconv.FormatInt(c.Limits.MaxSourceBytes, 10))
	}
	if c.Limits.MaxIncludeDepth != 0 {
		a = append(a, "-fmax-include-depth="+strconv.Itoa(c.Limits.MaxIncludeDepth))
	}
	return a
}
