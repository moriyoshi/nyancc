package nyancc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"runtime"
	"sort"
	"strconv"
	"unsafe"

	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// intNativeTemplate names a compiled C-ABI function. Symbol relocations for
// generated calls refer to the named function's entry-address slot.
type intNativeTemplate struct {
	name          string
	template      *execution.Template
	captureBody   string
	captureArch   string
	captureResult abiRecordReturn
	// goGroup: a [[nyancc::go_abi]] body, bound with the other members of the
	// program's group so that they can call each other directly.
	goGroup bool
	// frame is the call frame table of the code in an ELF object.
	frame objectFrame
}

// hostWordBytes is the size of an address stored in native data.
const hostWordBytes = strconv.IntSize / 8

// boundIntTemplates owns executable code and pinned call slots and data. The
// owner must keep it alive during calls, and calls must finish before close.
type boundIntTemplates struct {
	codes map[string]*execution.Code
	slots []uint64
	data  [][]byte
	pin   runtime.Pinner
}

func bindIntTemplates(templates []intNativeTemplate) (*boundIntTemplates, error) {
	return bindIntTemplatesWithData(templates, nil)
}

func bindIntTemplatesWithData(templates []intNativeTemplate, data map[string]uint64) (*boundIntTemplates, error) {
	objects := make(map[string]frontend.NativeDataObject, len(data))
	for name, value := range data {
		contents := make([]byte, 8)
		binary.LittleEndian.PutUint64(contents, value)
		objects[name] = frontend.NativeDataObject{Size: 8, Align: 8, Contents: contents}
	}
	return bindIntTemplatesWithObjects(templates, objects)
}

func bindIntTemplatesWithObjects(templates []intNativeTemplate, data map[string]frontend.NativeDataObject) (*boundIntTemplates, error) {
	return bindIntTemplatesWithExternal(templates, data, nil, nil)
}

// bindIntTemplatesWithExternal resolves external functions and objects by their
// native addresses. The caller must keep external resources alive until all
// calls have finished and the returned binding has been closed.
func bindIntTemplatesWithExternal(templates []intNativeTemplate, data map[string]frontend.NativeDataObject, functions, objects map[string]uintptr) (*boundIntTemplates, error) {
	b := &boundIntTemplates{codes: make(map[string]*execution.Code, len(templates)), slots: make([]uint64, len(templates)+len(functions))}
	names := make(map[string]bool, len(templates)+len(functions))
	for i, item := range templates {
		if item.name == "" || (item.template == nil) == (item.captureBody == "") {
			return nil, fmt.Errorf("invalid native template at index %d", i)
		}
		if names[item.name] {
			return nil, fmt.Errorf("duplicate native template %q", item.name)
		}
		names[item.name] = true
	}
	functionKeys := make([]string, 0, len(functions))
	for name, address := range functions {
		if name == "" || address == 0 {
			return nil, fmt.Errorf("invalid external function %q", name)
		}
		if names[name] {
			return nil, fmt.Errorf("external function %q collides with template", name)
		}
		names[name] = true
		functionKeys = append(functionKeys, name)
	}
	sort.Strings(functionKeys)
	for name, address := range objects {
		if name == "" || address == 0 {
			return nil, fmt.Errorf("invalid external object %q", name)
		}
		if names[name] {
			return nil, fmt.Errorf("external object %q collides with function", name)
		}
		if _, ok := data[name]; ok {
			return nil, fmt.Errorf("external object %q collides with native data", name)
		}
	}
	keys := make([]string, 0, len(data))
	maxInt := int(^uint(0) >> 1)
	for name, obj := range data {
		if name == "" {
			return nil, fmt.Errorf("invalid native data name")
		}
		if names[name] {
			return nil, fmt.Errorf("native data %q collides with template", name)
		}
		if obj.Size <= 0 || obj.Align <= 0 || obj.Align&(obj.Align-1) != 0 || obj.Size > maxInt-(obj.Align-1) || len(obj.Contents) > obj.Size {
			return nil, fmt.Errorf("invalid native data layout for %q", name)
		}
		for _, addr := range obj.Addresses {
			if addr.Offset < 0 || obj.Size < hostWordBytes || addr.Offset > obj.Size-hostWordBytes || addr.Symbol == "" {
				return nil, fmt.Errorf("invalid native data address for %q", name)
			}
			if addr.Function {
				if !names[addr.Symbol] || addr.Addend != 0 {
					return nil, fmt.Errorf("invalid native function address %q", addr.Symbol)
				}
			} else if _, ok := data[addr.Symbol]; !ok {
				if _, ok := objects[addr.Symbol]; !ok {
					return nil, fmt.Errorf("unknown native data symbol %q", addr.Symbol)
				}
			}
		}
		keys = append(keys, name)
	}
	sort.Strings(keys)
	if len(b.slots) != 0 {
		b.pin.Pin(&b.slots[0])
	}
	bindings := make(execution.Symbols, len(templates)+len(data)+len(functions)+len(objects))
	for i, item := range templates {
		bindings[item.name] = uint64(uintptr(unsafe.Pointer(&b.slots[i])))
	}
	for i, name := range functionKeys {
		index := len(templates) + i
		b.slots[index] = uint64(functions[name])
		bindings[name] = uint64(uintptr(unsafe.Pointer(&b.slots[index])))
	}
	for name, address := range objects {
		bindings[name] = uint64(address)
	}
	localObjects := make(map[string][]byte, len(data))
	for _, name := range keys {
		obj := data[name]
		backing := make([]byte, obj.Size+obj.Align-1)
		b.pin.Pin(&backing[0])
		b.data = append(b.data, backing)
		base := uintptr(unsafe.Pointer(&backing[0]))
		padding := int((-base) & uintptr(obj.Align-1))
		object := backing[padding : padding+obj.Size]
		copy(object, obj.Contents)
		localObjects[name] = object
		bindings[name] = uint64(uintptr(unsafe.Pointer(&object[0])))
	}
	if err := b.bindGoGroup(templates, bindings); err != nil {
		return nil, errors.Join(err, b.close())
	}
	for _, item := range templates {
		if item.goGroup && frontend.GoABISplit {
			continue // bound by bindGoGroup
		}
		if item.captureBody != "" {
			code, err := bindCEntry(item.captureArch, uintptr(bindings[item.captureBody]), item.captureResult)
			if err != nil {
				return nil, errors.Join(fmt.Errorf("bind C entry %q: %w", item.name, err), b.close())
			}
			b.codes[item.name] = code
			continue
		}
		// Bind accepts only symbols used by the template. Built-in symbols are
		// left for the template's own resolver.
		needed := make(execution.Symbols)
		for _, reloc := range item.template.Relocations() {
			if !reloc.NeedsCodeBase() {
				if addr, ok := bindings[reloc.Symbol]; ok {
					needed[reloc.Symbol] = addr
				}
			}
		}
		code, err := item.template.Bind(needed)
		if err != nil {
			return nil, errors.Join(fmt.Errorf("bind native template %q: %w", item.name, err), b.close())
		}
		b.codes[item.name] = code
	}
	entries := make(map[string]uint64, len(templates)+len(functions))
	for name, address := range functions {
		entries[name] = uint64(address)
	}
	for i, item := range templates {
		entry, err := b.codes[item.name].EntryAddress()
		if err != nil {
			return nil, errors.Join(fmt.Errorf("native template %q entry: %w", item.name, err), b.close())
		}
		b.slots[i] = uint64(entry)
		entries[item.name] = uint64(entry)
	}
	for _, name := range keys {
		for _, addr := range data[name].Addresses {
			base := bindings[addr.Symbol]
			if addr.Function {
				base = entries[addr.Symbol]
			}
			var value uint64
			if addr.Addend >= 0 {
				add := uint64(addr.Addend)
				if base > ^uint64(0)-add {
					return nil, errors.Join(fmt.Errorf("native data address overflow for %q", name), b.close())
				}
				value = base + add
			} else {
				// Avoid negating MinInt64 in signed arithmetic.
				sub := uint64(-(addr.Addend + 1)) + 1
				if base < sub {
					return nil, errors.Join(fmt.Errorf("native data address underflow for %q", name), b.close())
				}
				value = base - sub
			}
			if hostWordBytes == 4 {
				if value > math.MaxUint32 {
					return nil, errors.Join(fmt.Errorf("native data address overflow for %q", name), b.close())
				}
				binary.LittleEndian.PutUint32(localObjects[name][addr.Offset:addr.Offset+4], uint32(value))
			} else {
				binary.LittleEndian.PutUint64(localObjects[name][addr.Offset:addr.Offset+8], value)
			}
		}
	}
	return b, nil
}

// close requires that no calls into any code in the batch are active or may
// begin. Raw generated-to-generated calls do not acquire a Code reference.
func (b *boundIntTemplates) close() error {
	if b == nil {
		return nil
	}
	var errs []error
	for name, code := range b.codes {
		if err := code.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close native template %q: %w", name, err))
		} else {
			delete(b.codes, name)
		}
	}
	if len(errs) == 0 {
		b.pin.Unpin()
		b.slots = nil
		b.data = nil
	}
	return errors.Join(errs...)
}

// bindGoGroup binds the go_abi bodies as one execution.BindGroup, so that
// self and mutual recursion and direct calls between them resolve to the
// members' entries. The group is one mapping and one registration with the Go
// runtime. Other Go releases bind them one by one (they cannot call each
// other, which the lowering has refused).
func (b *boundIntTemplates) bindGoGroup(templates []intNativeTemplate, bindings execution.Symbols) error {
	if !frontend.GoABISplit {
		return nil
	}
	var members []execution.Member
	names := make(map[string]bool)
	for _, item := range templates {
		if item.goGroup {
			members = append(members, execution.Member{Name: item.name, Template: item.template})
			names[item.name] = true
		}
	}
	if len(members) == 0 {
		return nil
	}
	needed := make(execution.Symbols)
	for _, member := range members {
		for _, reloc := range member.Template.Relocations() {
			if reloc.NeedsCodeBase() || names[reloc.Symbol] {
				continue
			}
			if addr, ok := bindings[reloc.Symbol]; ok {
				needed[reloc.Symbol] = addr
			}
		}
	}
	codes, err := execution.BindGroup(members, needed)
	if err != nil {
		return fmt.Errorf("bind Go-ABI functions: %w", err)
	}
	for i, member := range members {
		b.codes[member.Name] = codes[i]
	}
	return nil
}
