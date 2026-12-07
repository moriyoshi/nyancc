package nyancc

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	baobindings "github.com/moriyoshi/bao/bindings"
	baobuild "github.com/moriyoshi/bao/build"
	baosymedit "github.com/moriyoshi/bao/symedit"
	baotoolchain "github.com/moriyoshi/bao/toolchain"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

//go:embed library/syso_exit.c
var sysoExitImplementation string

//go:embed library/goasm_exit.c
var goAssemblyExitImplementation string

// SysoOptions controls the Go package written by Bao. Output names a new
// package directory. Sysroot and Linker select the producer tools for the
// target. Exports maps selected C symbols to exported Go names. A nil map
// selects extern "Go" definitions and capitalizes their initial letters.
// SystemLibraries adds target shared libraries to Bao's default set. The
// emitter supplies libatomic.so.1 when the object imports atomic helpers.
type SysoOptions struct {
	Output, Package string
	Sysroot, Linker string
	Exports         map[string]string
	SystemLibraries []string
}

// EmitSysoPackage uses Bao to package Nyancc's Linux C ABI object with typed Go
// bindings. The package includes its .syso objects, Go declarations and ABI
// adapters. Bao supplies the transition from Go to the native image.
// With CGO_ENABLED=0, the package uses PureGo's shared runtime bootstrap.
// With CGO_ENABLED=1, build Go consumers with -ldflags=-linkmode=internal.
// Entries can be called from variable initializers in the generated package.
// Native definitions are namespaced by the output directory so different
// packages can use the same C identifiers. Undefined imports keep their names.
// Freestanding sources can use the bundled string and bit functions and
// memalignment. Bao still uses the target glibc sysroot to package the image.
// C calls to exit and quick_exit run callbacks registered through libc.
// Native adapters support by-value record, complex floating, and bit-precise
// parameters and results in fixed and variadic signatures. Unions and structs
// with bit-fields or anonymous members use named byte arrays containing the
// C object representation.
// Long double and long double complex use opaque [16]byte and [32]byte
// values in the target's native format. AMD64 uses little-endian x87 extended
// precision in the first 10 bytes, with zero padding. Arm64 uses little-endian
// IEEE binary128. Complex carriers store the real part first.
// The native frame supplies the C alignment for these values and structs.
// Go fields for atomic C members carry by-value snapshots of the underlying
// values. Access to live atomic C objects uses C atomic operations.
// A bit-precise integer uses the Go integer type of the same storage width.
// Variadic entries accept bool, fixed-width integers, uintptr, float32,
// float64, complex64, complex128, the long double byte arrays above, and
// generated record carriers in their Go ...any tail. Scalar arguments use
// C's default argument promotions. Go carriers are generated for supported
// records found in entry signatures or used with va_arg in linked functions.
func EmitSysoPackage(ctx context.Context, source TranslationUnit, spec compile.TargetSpec, options SysoOptions) error {
	return EmitSysoPackageUnits(ctx, []TranslationUnit{source}, spec, options)
}

// EmitSysoPackageUnits links C translation units together before passing one
// native image to Bao. A prototype in one unit can mark an extern "Go"
// definition in another, and each unit keeps its own internal linkage.
func EmitSysoPackageUnits(ctx context.Context, sources []TranslationUnit, spec compile.TargetSpec, options SysoOptions) error {
	if options.Output == "" {
		return fmt.Errorf("syso output requires a package directory")
	}
	output := options.Output
	volumeLen := len(filepath.VolumeName(output))
	for len(output) > volumeLen+1 && os.IsPathSeparator(output[len(output)-1]) {
		output = output[:len(output)-1]
	}
	if len(sources) == 0 {
		return fmt.Errorf("no C translation units")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	target, err := newHostableTarget(spec)
	if err != nil {
		return err
	}
	arch := target.Architecture()
	object, err := newELFObject(arch)
	if err != nil {
		return err
	}
	exitRegistration := libraryDefinition{
		accepts: func(name string) bool { return name == "atexit" || name == "at_quick_exit" },
		source:  sysoExitImplementation,
		name:    "<nyancc/syso_exit.c>",
	}
	linked, libraryFunctions, err := linkObjectSources(sources, arch, "syso", true, exitRegistration, unwindGoLibrary)
	if err != nil {
		return err
	}
	packageName := options.Package
	if packageName == "" {
		packageName = "native"
	}
	entries, manifest, err := sysoBindings(linked, options.Exports, packageName, arch)
	if err != nil {
		return err
	}
	object.libraryFunctions = libraryFunctions
	// No .eh_frame: Bao repackages the object's sections for Go's linker
	// (its own .bao.* sections) and discards the rest, and the Go runtime
	// does not read .eh_frame (docs/IMPLEMENTATION_DEFINED.md, ".eh_frame").
	code, err := emitLinkedObject(object, linked, target, abi.C, max(16, spec.LoopAlignment))
	if err != nil {
		return err
	}
	defined, err := baosymedit.Defined(code)
	if err != nil {
		return err
	}
	destination, err := filepath.Abs(output)
	if err != nil {
		return err
	}
	identity := sha256.Sum256([]byte(destination))
	renames := baosymedit.Prefix(defined, fmt.Sprintf("nyancc_%x_", identity[:12]))
	for i, function := range manifest.Functions {
		symbol, ok := renames[function.Symbol]
		if !ok {
			return fmt.Errorf("syso binding %q has no native symbol %q", function.Name, function.Symbol)
		}
		manifest.Functions[i].Symbol = symbol
	}
	work, err := os.MkdirTemp(filepath.Dir(output), ".nyancc-syso-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	input := filepath.Join(work, "source.o")
	if err := os.WriteFile(input, code, 0600); err != nil {
		return err
	}
	signatures, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	signatureFile := filepath.Join(work, "signatures.json")
	if err := os.WriteFile(signatureFile, signatures, 0600); err != nil {
		return err
	}
	var diagnostics bytes.Buffer
	staged := filepath.Join(work, "package")
	systemLibraries := options.SystemLibraries
	usesLibatomic := slices.ContainsFunc(object.symbols, func(symbol elfSymbol) bool {
		return symbol.entry.Shndx == elfNull && strings.HasPrefix(symbol.name, "__atomic_")
	})
	if usesLibatomic && !slices.Contains(systemLibraries, atomicLibraryName) {
		systemLibraries = append(slices.Clone(systemLibraries), atomicLibraryName)
	}
	err = baobuild.Run(ctx, baobuild.Options{
		Input: input, Output: staged, Target: "linux/" + arch, Package: packageName,
		Sysroot: options.Sysroot, Linker: options.Linker, Bindings: signatureFile,
		RedefineSymbols: renames,
		Linux:           baobuild.LinuxOptions{SystemLibraries: systemLibraries}, Stderr: &diagnostics,
	})
	if err != nil {
		if diagnostics.Len() != 0 {
			return fmt.Errorf("Bao syso translation: %w\n%s", err, strings.TrimSpace(diagnostics.String()))
		}
		return fmt.Errorf("Bao syso translation: %w", err)
	}
	if err := installBaoRuntimeInitializer(staged, arch); err != nil {
		return err
	}
	if err := installBaoRuntimeProvider(staged, packageName, arch); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(staged, "nyancc_entries_linux_"+arch+".go"), entries, 0644); err != nil {
		return err
	}
	return baotoolchain.Publish(staged, output)
}

func sysoBindings(linked *frontend.LinkedIntProgram, exports map[string]string, packageName, arch string) ([]byte, baobindings.Manifest, error) {
	var manifest baobindings.Manifest
	if !token.IsIdentifier(packageName) || packageName == "_" {
		return nil, manifest, fmt.Errorf("invalid Go package name %q", packageName)
	}
	if exports == nil {
		exports = make(map[string]string, len(linked.GoExports))
		for name := range linked.GoExports {
			first, n := utf8.DecodeRuneInString(name)
			exports[name] = string(unicode.ToUpper(first)) + name[n:]
		}
	}
	if len(exports) == 0 {
		return nil, manifest, fmt.Errorf(`syso output requires an extern "Go" definition or an explicit export`)
	}
	definitions := make(map[string]*frontend.IntFunction, len(linked.Functions))
	for _, fn := range linked.Functions {
		if linked.Exports[fn.Definition.Name] == fn.Symbol {
			definitions[fn.Definition.Name] = fn.Definition
		}
	}
	symbols := make([]string, 0, len(exports))
	for name := range exports {
		symbols = append(symbols, name)
	}
	sort.Strings(symbols)
	names := make(map[string]bool, len(exports))
	entries := make([]goNativeBinding, 0, len(symbols))
	for _, symbol := range symbols {
		fn := definitions[symbol]
		if fn == nil || linked.Exports[symbol] != symbol {
			return nil, manifest, fmt.Errorf("syso output has no external definition of %q", symbol)
		}
		if arch == "386" && (fn.Variadic || recordSignature(fn.Result, fn.Params)) {
			return nil, manifest, unsupported386(fmt.Sprintf("syso entry %q: functions that take or return records, complex values or long double, or are variadic", symbol))
		}
		name := exports[symbol]
		if !token.IsIdentifier(name) || !token.IsExported(name) || names[name] || name == "FinalizeRuntime" || strings.HasPrefix(name, "TLS") || strings.HasPrefix(name, "SymbolAddr") {
			return nil, manifest, fmt.Errorf("invalid, duplicate or reserved Go binding name %q", name)
		}
		names[name] = true
		entries = append(entries, goNativeBinding{
			symbol: symbol, name: name, definition: fn,
		})
	}
	manifest = baobindings.Manifest{Schema: 1, ABI: "c", Functions: make([]baobindings.Function, len(entries))}
	decl, err := emitGoNativeBindings(linked, entries, packageName, arch, goNativePrefix(entries), baoRuntimeReady, manifest.Functions)
	return decl, manifest, err
}

func sysoScalarType(t frontend.CType) string {
	if scalar, ok := goAssemblyType(t); ok {
		return scalar.goType
	}
	return ""
}
