package nyancc

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/nyanjit/nyancc/frontend/cparse"
	"github.com/nyanjit/nyancc/frontend/ctypes"
)

// Frontend returns the front-end part of the configuration as a cparse.Config,
// the single configuration struct of the published front end. The driver-only
// fields of Config (the entry ABI, diagnostics color and the like) have no counterpart there: they concern code generation.
//
// The mapping, which is what ParseArgs fills in for the front-end options:
//
//	-target, --target       Target (with the go_abi arity limits of the backend)
//	-std=                   Standard
//	-ffreestanding          Freestanding
//	-D, -U, -undef          Macros, NoPlatformMacros
//	-iquote, -I, -isystem,  Quote, Include, System, After (each directory as an
//	-idirafter, -nostdinc   os.DirFS root; NoStandardHeaders)
//	-include FILE           ForcedIncludes (the file's directory becomes a last
//	                        Quote root and its base name is the include name)
//	-fsigned-char,          Target (plain char signedness, Config.Char)
//	-funsigned-char
//	-fucontext-no-sigmask,  Features
//	-funwind-longjmp,
//	-fblunt-setjmp-memory
//	-w, -Werror, -W...      Warnings
//	-fmax-source-bytes=,    Limits.MaxSourceBytes, Limits.MaxIncludeDepth
//	-fmax-include-depth=
//
// A target name the front end does not know leaves Target at the host. The
// caller sets SourceDir (the directory of the source file, for quoted
// includes), Warn and Time.
func (c *Config) Frontend() cparse.Config {
	arch := c.Arch
	if arch == "" {
		arch = runtime.GOARCH
	}
	var f cparse.Config
	if t, err := ctypes.TargetFor(arch); err == nil {
		f.Target = t.WithGoABILimits(abi.MaxArgumentsFor(arch), abi.MaxGoCallArgumentsFor(arch)).WithPlainChar(c.Char)
	}
	f.Standard = cparse.C23
	if c.Std == StdGNU23 {
		f.Standard = cparse.GNU23
	}
	f.Freestanding = c.Freestanding
	for _, m := range c.Macros {
		f.Macros = append(f.Macros, cparse.Macro{Undefine: m.Undefine, Text: m.Text})
	}
	f.NoPlatformMacros = c.NoPlatformMacros
	dirs := func(list []string) (out []fs.FS) {
		for _, d := range list {
			out = append(out, os.DirFS(d))
		}
		return out
	}
	f.Quote, f.Include, f.System, f.After = dirs(c.QuoteDirs), dirs(c.IncludeDirs), dirs(c.SystemDirs), dirs(c.AfterDirs)
	f.NoStandardHeaders = c.NoStdInc
	for _, file := range c.ForcedIncludes {
		f.Quote = append(f.Quote, os.DirFS(filepath.Dir(file)))
		f.ForcedIncludes = append(f.ForcedIncludes, filepath.Base(file))
	}
	f.Features = cparse.Features{UContextNoSigmask: c.UContextNoSigmask, UnwindLongjmp: c.UnwindLongjmp, BluntSetjmpMemory: c.BluntSetjmpMemory}
	f.Warnings = c.Warnings
	f.Limits = cparse.Limits{MaxSourceBytes: c.SourceLimit(), MaxIncludeDepth: c.Limits.MaxIncludeDepth}
	return f
}
