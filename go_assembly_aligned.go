package nyancc

import (
	"fmt"
	"math"
	"slices"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

const goAssemblyDataInitSymbol = "c:go:data-init"

type goAssemblyPreparedData struct {
	objects   []goAssemblyObject
	functions []objectFunction
	indirect  map[string]bool
}

type goAssemblyAlignedObject struct {
	slot, backing, image string
}

// The Go linker aligns ordinary data to at most 32 bytes. For objects with
// stronger alignment, reserve extra space and initialize an address slot
// pointing at an aligned interior address. References and pointer initializers
// use that same address for the lifetime of the package.
// Pointer initializers for imported symbols also need a runtime relocation.
func prepareGoAssemblyData(target compile.Target, objects []goAssemblyObject, functions []objectFunction, names, importSlots map[string]string) (*goAssemblyPreparedData, error) {
	aligned := make(map[string]goAssemblyAlignedObject)
	for _, obj := range objects {
		if obj.image.Align <= goAssemblyMaxDataAlignment {
			continue
		}
		if obj.image.Size < 0 || obj.image.Size > math.MaxInt-(obj.image.Align-1) ||
			len(obj.image.Contents) > obj.image.Size || obj.image.Align&(obj.image.Align-1) != 0 {
			return nil, fmt.Errorf("invalid aligned Go assembly storage for %q", obj.Declaration.Name)
		}
		plan := goAssemblyAlignedObject{
			slot:    "c:aligned-data:slot:" + obj.Symbol,
			backing: "c:aligned-data:backing:" + obj.Symbol,
			image:   "c:aligned-data:image:" + obj.Symbol,
		}
		aligned[obj.Symbol] = plan
		names[plan.slot] = names[obj.Symbol]
		names[plan.backing] = names[obj.Symbol] + "_backing"
		names[plan.image] = names[obj.Symbol] + "_image"
	}
	if len(aligned) == 0 && len(importSlots) == 0 {
		return nil, nil
	}

	result := &goAssemblyPreparedData{indirect: make(map[string]bool, len(aligned))}
	b := nyanjit.NewBuilder()
	address := func(symbol string) nyanjit.Value {
		if plan, ok := aligned[symbol]; ok {
			return b.Load64(b.Symbol(plan.slot))
		}
		if slot := importSlots[symbol]; slot != "" {
			return b.Load64(b.Symbol(slot))
		}
		return b.CastUnsigned(b.Symbol(symbol), 64)
	}
	runtimeAddress := func(reloc frontend.NativeDataAddress) bool {
		_, alignedObject := aligned[reloc.Symbol]
		return importSlots[reloc.Symbol] != "" || alignedObject && !reloc.Function
	}
	var copyUsed bool
	for _, obj := range objects {
		image := obj.image
		image.Addresses = nil
		for _, reloc := range obj.image.Addresses {
			if !runtimeAddress(reloc) {
				image.Addresses = append(image.Addresses, reloc)
			}
		}
		plan, dynamic := aligned[obj.Symbol]
		if !dynamic {
			obj.image = image
			result.objects = append(result.objects, obj)
			continue
		}

		result.indirect[obj.Symbol] = true
		align := uintptr(image.Align)
		size := image.Size
		base := b.CastUnsigned(b.Symbol(plan.backing), 64)
		alignedBase := b.And(b.Add(base, b.ConstBits(64, uint64(align-1))), b.ConstBits(64, uint64(-align)))
		b.Store64(b.Symbol(plan.slot), alignedBase)
		slot := goAssemblyObject{
			LinkedIntObject: frontend.LinkedIntObject{Symbol: plan.slot, Declaration: obj.Declaration},
			image:           frontend.NativeDataObject{Size: 8, Align: 8},
		}
		backing := goAssemblyObject{
			LinkedIntObject: frontend.LinkedIntObject{Symbol: plan.backing, Declaration: obj.Declaration},
			image:           frontend.NativeDataObject{Size: size + int(align) - 1, Align: 1},
		}
		result.objects = append(result.objects, slot, backing)
		if len(image.Contents) != 0 || len(image.Addresses) != 0 {
			copyUsed = true
			b.CallC(b.Load64(b.Symbol(objectMoveSymbol)), alignedBase, b.Symbol(plan.image), b.ConstBits(64, uint64(size)))
			image.Align = 1
			result.objects = append(result.objects, goAssemblyObject{
				LinkedIntObject: frontend.LinkedIntObject{Symbol: plan.image, Declaration: obj.Declaration},
				image:           image,
			})
		}
	}
	// All slots now contain the final addresses. Apply only the relocations
	// that the Go linker could not resolve, including ones in the TLS image.
	var fixups bool
	for _, obj := range objects {
		for _, reloc := range obj.image.Addresses {
			if !runtimeAddress(reloc) {
				continue
			}
			fixups = true
			if reloc.Offset < 0 || reloc.Offset > obj.image.Size-8 {
				return nil, fmt.Errorf("invalid address initializer for Go assembly object %q", obj.Declaration.Name)
			}
			dest := b.Add(address(obj.Symbol), b.ConstBits(64, uint64(reloc.Offset)))
			value := b.Add(address(reloc.Symbol), b.ConstBits(64, uint64(reloc.Addend)))
			b.Store64(dest, value)
		}
	}
	if len(aligned) == 0 && !fixups {
		return nil, nil
	}
	b.Return(b.ConstBits(64, 0))
	init, err := compileGoAssemblyNativeFunction(target, goAssemblyDataInitSymbol, b)
	if err != nil {
		return nil, err
	}
	result.functions = append(result.functions, init)
	if copyUsed && !slices.ContainsFunc(functions, func(fn objectFunction) bool { return fn.name == objectMoveSymbol }) {
		helpers, err := objectMemoryTemplates(target, compile.ContextExternal, objectMoveSymbol)
		if err != nil {
			return nil, err
		}
		for _, helper := range helpers {
			result.functions = append(result.functions, objectFunction{name: helper.name, internal: true, template: helper.template})
		}
	}
	return result, nil
}
