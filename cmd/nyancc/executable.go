package main

import (
	"bytes"
	"debug/elf"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc"
)

type executableOptions struct {
	path, driver, sysroot string
	libraries             []string
	nostdlib              bool
}

func linkExecutable(units []nyancc.TranslationUnit, opts options, stderr io.Writer) error {
	output, err := filepath.Abs(opts.executable.path)
	if err != nil {
		return err
	}
	if existing, err := os.Stat(output); err == nil {
		for _, source := range opts.sources {
			if input, err := os.Stat(source); err == nil && os.SameFile(existing, input) {
				return fmt.Errorf("executable output would replace input %q", source)
			}
		}
	}
	target := compile.TargetSpec{Architecture: opts.target}
	var object []byte
	if opts.executable.nostdlib {
		object, err = nyancc.EmitFreestandingExecutableObjectUnits(units, target)
	} else {
		object, err = nyancc.EmitObjectUnits(units, target, abi.C)
	}
	if err != nil {
		return err
	}
	arch, hasAtomicImports, hasRuntimeImports, hasDlsym, err := executableObjectInfo(object)
	if err != nil {
		return err
	}
	driver := opts.executable.driver
	if driver == "" {
		if (arch == runtime.GOARCH || arch == "386" && runtime.GOARCH == "amd64") && runtime.GOOS == "linux" {
			driver = "cc"
		} else {
			driver = map[string]string{"amd64": "x86_64-linux-gnu-gcc", "arm64": "aarch64-linux-gnu-gcc", "386": "x86_64-linux-gnu-gcc"}[arch]
		}
	}
	stage, err := os.MkdirTemp(filepath.Dir(output), ".nyancc-link-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	input := filepath.Join(stage, "source.o")
	if err := os.WriteFile(input, object, 0600); err != nil {
		return err
	}
	image := filepath.Join(stage, "executable")
	// --eh-frame-hdr makes the linker build .eh_frame_hdr and PT_GNU_EH_FRAME,
	// the binary search table that dl_iterate_phdr based unwinders (libgcc,
	// glibc's backtrace) find the FDEs of the object by. The compiler driver
	// passes it by default for dynamic links, not always for static ones.
	args := []string{"-o", image, input, "-Wl,--eh-frame-hdr"}
	if arch == "386" {
		// 386 objects are not position independent (docs/PLAN-386.md, D6).
		args = append([]string{"-m32", "-no-pie"}, args...)
	}
	if opts.executable.sysroot != "" {
		args = append(args, "--sysroot="+opts.executable.sysroot)
	}
	if opts.executable.nostdlib {
		args = append(args, "-nostdlib", "-static", "-no-pie", "-Wl,-e,"+nyancc.FreestandingStartSymbol)
	}
	args = append(args, opts.executable.libraries...)
	if opts.executable.nostdlib && hasRuntimeImports {
		// -nostdlib drops the compiler runtime too, but generated code calls
		// it for operations such as long double conversions on arm64.
		args = append(args, "-lgcc")
	}
	if !opts.executable.nostdlib {
		args = append(args, "-pthread", "-lm")
		if hasAtomicImports {
			args = append(args, "-latomic")
		}
		if hasDlsym {
			// The interposed longjmp finds libc's with dlsym(RTLD_NEXT); glibc
			// before 2.34 keeps it in libdl (an empty stub since).
			args = append(args, "-ldl")
		}
	}
	linker := exec.Command(driver, args...)
	linker.Stdout, linker.Stderr = stderr, stderr
	if err := linker.Run(); err != nil {
		return fmt.Errorf("link %q with %s: %w", opts.executable.path, driver, err)
	}
	return os.Rename(image, output)
}

func executableObjectInfo(object []byte) (arch string, atomicImports, runtimeImports, dlsym bool, err error) {
	file, err := elf.NewFile(bytes.NewReader(object))
	if err != nil {
		return "", false, false, false, err
	}
	defer file.Close()
	switch file.Machine {
	case elf.EM_X86_64:
		arch = "amd64"
	case elf.EM_AARCH64:
		arch = "arm64"
	case elf.EM_386:
		arch = "386"
	default:
		return "", false, false, false, fmt.Errorf("unsupported executable target %s", file.Machine)
	}
	symbols, err := file.Symbols()
	if err != nil {
		return "", false, false, false, err
	}
	for _, symbol := range symbols {
		if symbol.Section != elf.SHN_UNDEF {
			continue
		}
		if strings.HasPrefix(symbol.Name, "__start_") || strings.HasPrefix(symbol.Name, "__stop_") {
			continue // bounds of a section, defined by the linker
		}
		if symbol.Name == "dlsym" {
			dlsym = true
		}
		if strings.HasPrefix(symbol.Name, "__atomic_") {
			atomicImports = true
		} else if strings.HasPrefix(symbol.Name, "__") {
			runtimeImports = true
		}
	}
	return arch, atomicImports, runtimeImports, dlsym, nil
}
