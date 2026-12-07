package nyancc

import "github.com/nyanjit/nyancc/internal/frontend"

type goAssemblyObject struct {
	frontend.LinkedIntObject
	image frontend.NativeDataObject
}

// goAssemblyReachable follows both code and static initializer relocations.
// Undefined symbols are left for the emitter to diagnose.
func goAssemblyReachable(linked *frontend.LinkedIntProgram, functions []objectFunction, roots []string) ([]objectFunction, []goAssemblyObject, error) {
	code := make(map[string]int, len(functions))
	for i, fn := range functions {
		code[fn.name] = i
	}
	objects := make(map[string]*frontend.IntObjectDecl, len(linked.Objects))
	for _, obj := range linked.Objects {
		objects[obj.Symbol] = obj.Declaration
	}
	queue := append([]string(nil), roots...)
	seen := make(map[string]bool)
	images := make(map[string]frontend.NativeDataObject)
	for len(queue) != 0 {
		name := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if seen[name] {
			continue
		}
		seen[name] = true
		if i, ok := code[name]; ok {
			for _, reloc := range functions[i].relocations() {
				queue = append(queue, reloc.Symbol)
			}
		} else if decl := objects[name]; decl != nil {
			image, err := frontend.InitializeCObject(decl, linked.ObjectTargets, linked.Targets)
			if err != nil {
				return nil, nil, err
			}
			images[name] = image
			for _, address := range image.Addresses {
				queue = append(queue, address.Symbol)
			}
		}
	}
	var reachableCode []objectFunction
	for _, fn := range functions {
		if seen[fn.name] {
			reachableCode = append(reachableCode, fn)
		}
	}
	data := make([]goAssemblyObject, 0, len(images))
	for _, obj := range linked.Objects {
		if image, ok := images[obj.Symbol]; ok {
			data = append(data, goAssemblyObject{LinkedIntObject: obj, image: image})
		}
	}
	return reachableCode, data, nil
}
