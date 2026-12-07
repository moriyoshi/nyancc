package nyancc

import (
	"fmt"
	"github.com/nyanjit/nyancc/internal/frontend"
	"sort"
	"strings"
)

const goAssemblyMaxDataAlignment = 32

func goAssemblyDataNames(objects []frontend.LinkedIntObject) map[string]string {
	names := make(map[string]string, len(objects))
	for i, obj := range objects {
		names[obj.Symbol] = fmt.Sprintf("nyancc_data_%d", i)
	}
	return names
}

// goAssemblyData emits C storage as Go linker symbols that may contain
// addresses of other emitted symbols. These addresses designate static
// linker storage.
func goAssemblyData(objects []goAssemblyObject, names, functions map[string]string) (string, error) {
	var out strings.Builder
	for _, obj := range objects {
		decl := obj.Declaration
		if decl.ThreadLocal {
			return "", fmt.Errorf("Go assembly does not support thread-local object %q", decl.Name)
		}
		// The Go linker aligns these symbols according to their size, up to
		// 32 bytes on amd64 and arm64.
		image := obj.image
		if image.Align > goAssemblyMaxDataAlignment {
			return "", fmt.Errorf("Go assembly object %q requires unsupported alignment %d", decl.Name, image.Align)
		}
		name := names[obj.Symbol]
		if image.Size < 0 || len(image.Contents) > image.Size {
			return "", fmt.Errorf("invalid initializer size for Go assembly object %q", decl.Name)
		}
		addresses := append([]frontend.NativeDataAddress(nil), image.Addresses...)
		sort.Slice(addresses, func(i, j int) bool { return addresses[i].Offset < addresses[j].Offset })
		writeBytes := func(start, end int) {
			for i := start; i < min(end, len(image.Contents)); i++ {
				if b := image.Contents[i]; b != 0 {
					fmt.Fprintf(&out, "DATA %s<>+%d(SB)/1, $%d\n", name, i, b)
				}
			}
		}
		// Go assembly requires DATA directives for each symbol in offset order.
		end := 0
		for _, address := range addresses {
			target := names[address.Symbol]
			if address.Function {
				target = functions[address.Symbol]
			}
			if target == "" {
				return "", fmt.Errorf("Go assembly cannot resolve initializer symbol %q for %q within the emitted package", address.Symbol, decl.Name)
			}
			if address.Offset < 0 || address.Offset > image.Size-8 {
				return "", fmt.Errorf("invalid address initializer for Go assembly object %q", decl.Name)
			}
			if address.Offset < end {
				return "", fmt.Errorf("overlapping address initializers for Go assembly object %q", decl.Name)
			}
			writeBytes(end, address.Offset)
			end = address.Offset + 8
			fmt.Fprintf(&out, "DATA %s<>+%d(SB)/8, $%s<>%+d(SB)\n", name, address.Offset, target, address.Addend)
		}
		writeBytes(end, len(image.Contents))
		flags := "NOPTR"
		if decl.ReadOnly() {
			// The Go linker places RODATA symbols in a read-only section
			// (relocated by the linker for PIE or external linking).
			flags = "RODATA|NOPTR"
		}
		fmt.Fprintf(&out, "GLOBL %s<>(SB), %s, $%d\n", name, flags, max(image.Align, image.Size))
	}
	return out.String(), nil
}
