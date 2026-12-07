package nyancc

import (
	"fmt"
	"github.com/nyanjit/nyancc/internal/frontend"
	"maps"
	"slices"
	"strings"
)

type goAssemblyImport struct {
	symbol, library, native string
	slot, accessor          string
	object                  bool
	alignment               int
}

// A compiled C call loads the function address from its binding slot. For a
// data initializer the symbol denotes the native address itself, so the
// generated initializer loads it using a distinct relocation to the slot.
func (imp goAssemblyImport) slotSymbol() string { return "c:go:import:" + imp.symbol }

func goAssemblyImports(linked *frontend.LinkedIntProgram, functions []objectFunction, objects []goAssemblyObject, arch, prefix string) ([]goAssemblyImport, error) {
	references := make(map[string]bool)
	for _, fn := range functions {
		for _, reloc := range fn.relocations() {
			references[reloc.Symbol] = true
		}
	}
	for _, obj := range objects {
		for _, address := range obj.image.Addresses {
			references[address.Symbol] = true
		}
	}
	for _, fn := range functions {
		delete(references, fn.name)
	}
	for _, obj := range objects {
		delete(references, obj.Symbol)
	}

	functionDecls := make(map[string][]*frontend.IntFunctionDecl)
	objectDecls := make(map[string][]*frontend.IntObjectDecl)
	if linked.Hosted {
		for decl, symbol := range linked.Targets {
			if references[symbol] && linked.UndefinedFunctions[symbol] {
				functionDecls[symbol] = append(functionDecls[symbol], decl)
			}
		}
		for decl, symbol := range linked.ObjectTargets {
			if references[symbol] && !decl.Internal && !decl.ThreadLocal {
				objectDecls[symbol] = append(objectDecls[symbol], decl)
			}
		}
	}

	libc := hostedLibrary{arch: arch}
	libm := complexMathLibrary{}
	var imports []goAssemblyImport
	for _, symbol := range slices.Sorted(maps.Keys(references)) {
		imp := goAssemblyImport{symbol: symbol}
		imp.library, imp.native = goAssemblyRuntimeImport(symbol)
		if imp.native == "" {
			var err error
			imp.library, imp.native, err = goAssemblyHostedFunction(functionDecls[symbol], &libc, &libm)
			if err != nil {
				return nil, err
			}
		}
		if imp.native == "" && len(objectDecls[symbol]) != 0 {
			imp.object = true
			imp.library = goAssemblyLibcName
			for _, decl := range objectDecls[symbol] {
				name, err := libc.objectSymbol(decl)
				if err != nil {
					return nil, err
				}
				if name == "" {
					imp.native = ""
					break
				}
				imp.native = name
				if decl.Specified() {
					imp.alignment = max(imp.alignment, decl.Alignment, decl.Typ.Align())
				}
			}
		}
		if imp.native != "" {
			imp.slot = fmt.Sprintf("nyancc_import_%d", len(imports))
			imp.accessor = fmt.Sprintf("%sImportAddress%d", prefix, len(imports))
			imports = append(imports, imp)
		}
	}
	return imports, nil
}

func goAssemblyHostedFunction(decls []*frontend.IntFunctionDecl, libc *hostedLibrary, libm *complexMathLibrary) (library, native string, err error) {
	for _, decl := range decls {
		if decl.GoEntry {
			return "", "", nil
		}
		lib, name := goAssemblyLibmName, decl.Name
		if !isComplexMathDeclaration(decl) && !isFenvDeclaration(decl, libc.arch) {
			real, err := libm.isRealDeclaration(decl, libc.arch)
			if err != nil {
				return "", "", err
			}
			if !real {
				lib = goAssemblyLibcName
				if decl.Name == "__cxa_atexit" || decl.Name == "__cxa_at_quick_exit" {
					// Used by the bundled atexit; not declared by any standard header.
				} else if !isThreadsDeclaration(decl, libc.arch) {
					name, err = libc.functionSymbol(decl)
					if err != nil {
						return "", "", err
					}
				}
			}
		}
		if name == "" || native != "" && (lib != library || name != native) {
			return "", "", nil
		}
		library, native = lib, name
	}
	return library, native, nil
}

func writeGoAssemblyImportInit(out *strings.Builder, prefix string, imports []goAssemblyImport) {
	libraries := make(map[string]string)
	for i, imp := range imports {
		if libraries[imp.library] == "" {
			name := fmt.Sprintf("library%d", len(libraries))
			fmt.Fprintf(out, "\t%[1]s, err := %[2]sPureGo.Dlopen(%[3]q, %[2]sPureGo.RTLD_NOW|%[2]sPureGo.RTLD_LOCAL)\n", name, prefix, imp.library)
			out.WriteString("\tif err != nil { panic(err) }\n")
			libraries[imp.library] = name
		}
		fmt.Fprintf(out, "\taddress%d, err := %sPureGo.Dlsym(%s, %q)\n", i, prefix, libraries[imp.library], imp.native)
		out.WriteString("\tif err != nil { panic(err) }\n")
		if imp.alignment > 1 {
			fmt.Fprintf(out, "\tif address%d & %d != 0 { panic(%q) }\n", i, imp.alignment-1,
				fmt.Sprintf("native address for %q does not meet its declared alignment", imp.symbol))
		}
		fmt.Fprintf(out, "\t*%s() = address%d\n", imp.accessor, i)
	}
}
