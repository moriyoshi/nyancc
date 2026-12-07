package nyancc

import (
	"encoding/binary"
	"errors"
	"runtime"
	"strconv"
	"testing"
	"unsafe"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/moriyoshi/nyanjit/backend/goregister"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func nativeTestTemplate(t *testing.T, targetName string, fn compile.Func) *execution.Template {
	t.Helper()
	b := nyanjit.NewBuilder()
	x := b.ParamBits(64)
	if targetName == "" {
		b.Return(b.Add(x, b.Const(1)))
	} else {
		zero := b.NewLabel()
		b.Branch(b.IsZero(x), zero)
		result := b.CallC(b.Load64(b.Symbol(targetName)), b.Sub(x, b.Const(1)))
		b.Return(b.Add(result, b.Const(1)))
		b.Bind(zero)
		b.Return(b.Const(0))
	}
	p, err := b.Finish()
	if err != nil {
		t.Fatal(err)
	}
	target, err := compile.NewTarget(compile.TargetSpec{})
	if err != nil {
		t.Fatal(err)
	}
	u, err := compile.Lower(target, p, fn)
	if err != nil {
		t.Fatal(err)
	}
	tmpl, err := u.Template()
	if err != nil {
		t.Fatal(err)
	}
	return tmpl
}

func testNativePlatform(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" || strconv.IntSize != 64 {
		t.Skip("requires 64-bit Linux native execution")
	}
}

func TestBindIntTemplatesCycle(t *testing.T) {
	testNativePlatform(t)
	fn := compile.Func{ABI: abi.C, Context: compile.ContextForeign, Stack: compile.StackPolicy{Practice: abi.StackPlatform, BytesAvailable: 640}}
	b, err := bindIntTemplates([]intNativeTemplate{{name: "first", template: nativeTestTemplate(t, "second", fn)}, {name: "second", template: nativeTestTemplate(t, "first", fn)}})
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	runtime.GC()
	for _, name := range []string{"first", "second"} {
		got, err := b.codes[name].Call(7)
		if err != nil || got != 7 {
			t.Fatalf("%s: got %d, %v; want 7", name, got, err)
		}
	}
	code := b.codes["first"]
	if err := b.close(); err != nil {
		t.Fatal(err)
	}
	if _, err := code.EntryAddress(); !errors.Is(err, execution.ErrClosed) {
		t.Fatalf("entry after close: %v", err)
	}
	if err := b.close(); err != nil {
		t.Fatal(err)
	}
}

func TestBindIntTemplatesErrors(t *testing.T) {
	testNativePlatform(t)
	fn := compile.Func{ABI: abi.C, Context: compile.ContextForeign, Stack: compile.StackPolicy{Practice: abi.StackPlatform, BytesAvailable: 640}}
	good := nativeTestTemplate(t, "", fn)
	bad := nativeTestTemplate(t, "missing", fn)
	for _, items := range [][]intNativeTemplate{
		{{template: good}}, {{name: "nil"}}, {{name: "same", template: good}, {name: "same", template: good}}, {{name: "good", template: good}, {name: "bad", template: bad}},
	} {
		if got, err := bindIntTemplates(items); err == nil {
			got.close()
			t.Fatalf("bind %v unexpectedly succeeded", items)
		}
	}
}

func TestBindIntTemplatesManagedEntry(t *testing.T) {
	testNativePlatform(t)
	if !goregister.Supported() {
		t.Skip("Go runtime frame registration unavailable")
	}
	cfn := compile.Func{ABI: abi.C, Context: compile.ContextForeign, Stack: compile.StackPolicy{Practice: abi.StackPlatform, BytesAvailable: 640}}
	gofn := compile.Func{ABI: abi.Go, Context: compile.ContextGoManaged, AssumePointerFree: true, Stack: compile.StackPolicy{Practice: abi.StackPlatform, BytesAvailable: 640}}
	b, err := bindIntTemplates([]intNativeTemplate{{name: "entry", template: nativeTestTemplate(t, "leaf", gofn)}, {name: "leaf", template: nativeTestTemplate(t, "", cfn)}})
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	got, err := b.codes["entry"].Call(5)
	if err != nil || got != 6 {
		t.Fatalf("managed entry: got %d, %v; want 6", got, err)
	}
}

func TestBindIntTemplatesData(t *testing.T) {
	testNativePlatform(t)
	fn := compile.Func{ABI: abi.C, Context: compile.ContextForeign, Stack: compile.StackPolicy{Practice: abi.StackPlatform, BytesAvailable: 640}}
	builder := nyanjit.NewBuilder()
	address := builder.Symbol("object")
	old := builder.Load64(address)
	builder.Store64(address, builder.Add(old, builder.Const(1)))
	builder.Return(old)
	program, err := builder.Finish()
	if err != nil {
		t.Fatal(err)
	}
	target, err := compile.NewTarget(compile.TargetSpec{})
	if err != nil {
		t.Fatal(err)
	}
	unit, err := compile.Lower(target, program, fn)
	if err != nil {
		t.Fatal(err)
	}
	tmpl, err := unit.Template()
	if err != nil {
		t.Fatal(err)
	}
	b, err := bindIntTemplatesWithData([]intNativeTemplate{{name: "increment", template: tmpl}}, map[string]uint64{"object": 41})
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	runtime.GC()
	for _, want := range []uintptr{41, 42, 43} {
		got, err := b.codes["increment"].Call()
		if err != nil || got != want {
			t.Fatalf("got %d, %v; want %d", got, err, want)
		}
	}
}

func TestBindIntTemplatesDataOnlyAndCollisions(t *testing.T) {
	testNativePlatform(t)
	b, err := bindIntTemplatesWithData(nil, map[string]uint64{"object": 123})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.data) != 1 || binary.LittleEndian.Uint64(b.data[0]) != 123 {
		t.Fatalf("data-only storage: %v", b.data)
	}
	if err := b.close(); err != nil {
		t.Fatal(err)
	}
	if b.slots != nil {
		t.Fatal("closed storage retained")
	}
	if err := b.close(); err != nil {
		t.Fatal(err)
	}
	fn := compile.Func{ABI: abi.C, Context: compile.ContextForeign, Stack: compile.StackPolicy{Practice: abi.StackPlatform, BytesAvailable: 640}}
	tmpl := nativeTestTemplate(t, "", fn)
	for _, data := range []map[string]uint64{{"": 1}, {"name": 1}} {
		got, err := bindIntTemplatesWithData([]intNativeTemplate{{name: "name", template: tmpl}}, data)
		if err == nil {
			got.close()
			t.Fatalf("unexpected success for data %v", data)
		}
	}
}

func TestBindIntTemplatesObjects(t *testing.T) {
	testNativePlatform(t)
	fn := compile.Func{ABI: abi.C, Context: compile.ContextForeign, Stack: compile.StackPolicy{Practice: abi.StackPlatform, BytesAvailable: 640}}
	builder := nyanjit.NewBuilder()
	address := builder.Load64(builder.Symbol("pointer"))
	old := builder.Load64(address)
	builder.Store64(address, builder.Add(old, builder.Const(1)))
	builder.Return(old)
	program, err := builder.Finish()
	if err != nil {
		t.Fatal(err)
	}
	target, err := compile.NewTarget(compile.TargetSpec{})
	if err != nil {
		t.Fatal(err)
	}
	unit, err := compile.Lower(target, program, fn)
	if err != nil {
		t.Fatal(err)
	}
	tmpl, err := unit.Template()
	if err != nil {
		t.Fatal(err)
	}
	contents := make([]byte, 24)
	binary.LittleEndian.PutUint64(contents[16:], 41)
	b, err := bindIntTemplatesWithObjects([]intNativeTemplate{{name: "increment", template: tmpl}}, map[string]frontend.NativeDataObject{
		"array":   {Size: 32, Align: 64, Contents: contents},
		"pointer": {Size: 8, Align: 8, Addresses: []frontend.NativeDataAddress{{Symbol: "array", Addend: 16}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	// Sorted allocations put array first. Locate its aligned address inside its backing.
	base := uintptr(unsafe.Pointer(&b.data[0][0]))
	aligned := (base + 63) &^ 63
	if aligned%64 != 0 || aligned+32 > base+uintptr(len(b.data[0])) {
		t.Fatal("incorrect alignment")
	}
	runtime.GC()
	for _, want := range []uintptr{41, 42, 43} {
		got, err := b.codes["increment"].Call()
		if err != nil || got != want {
			t.Fatalf("got %d, %v; want %d", got, err, want)
		}
	}
}

func TestBindIntTemplatesObjectErrors(t *testing.T) {
	testNativePlatform(t)
	for _, objects := range []map[string]frontend.NativeDataObject{
		{"x": {Size: 0, Align: 8}},
		{"x": {Size: 8, Align: 3}},
		{"x": {Size: int(^uint(0) >> 1), Align: 8}},
		{"x": {Size: 1, Align: 1, Contents: []byte{1, 2}}},
		{"x": {Size: 8, Align: 8, Addresses: []frontend.NativeDataAddress{{Offset: -1, Symbol: "x"}}}},
		{"x": {Size: 8, Align: 8, Addresses: []frontend.NativeDataAddress{{Offset: 1, Symbol: "x"}}}},
		{"x": {Size: 8, Align: 8, Addresses: []frontend.NativeDataAddress{{Symbol: "missing"}}}},
		{"x": {Size: 8, Align: 8, Addresses: []frontend.NativeDataAddress{{Symbol: "x", Addend: -1 << 63}}}},
	} {
		if b, err := bindIntTemplatesWithObjects(nil, objects); err == nil {
			b.close()
			t.Fatalf("unexpected success for %+v", objects)
		}
	}
}

func TestBindIntTemplatesAddressAddends(t *testing.T) {
	testNativePlatform(t)
	b, err := bindIntTemplatesWithObjects(nil, map[string]frontend.NativeDataObject{
		"array": {Size: 24, Align: 16, Contents: []byte{9}},
		"pointers": {Size: 24, Align: 8, Addresses: []frontend.NativeDataAddress{
			{Offset: 0, Symbol: "array", Addend: 24},
			{Offset: 8, Symbol: "array", Addend: -1},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	arrayBase := uintptr(unsafe.Pointer(&b.data[0][0]))
	arrayOffset := int((-arrayBase) & 15)
	array := b.data[0][arrayOffset : arrayOffset+24]
	pointerBase := uintptr(unsafe.Pointer(&b.data[1][0]))
	pointerOffset := int((-pointerBase) & 7)
	pointers := b.data[1][pointerOffset : pointerOffset+24]
	if got, want := binary.LittleEndian.Uint64(pointers), uint64(arrayBase)+uint64(arrayOffset)+24; got != want {
		t.Fatalf("one-past address: got %#x, want %#x", got, want)
	}
	if got, want := binary.LittleEndian.Uint64(pointers[8:]), uint64(arrayBase)+uint64(arrayOffset)-1; got != want {
		t.Fatalf("negative addend: got %#x, want %#x", got, want)
	}
	if array[0] != 9 || binary.LittleEndian.Uint64(array[8:]) != 0 || binary.LittleEndian.Uint64(pointers[16:]) != 0 {
		t.Fatal("object initialization did not preserve zero-filled bytes")
	}
}

func TestBindExternalSymbols(t *testing.T) {
	testNativePlatform(t)
	fn := compile.Func{ABI: abi.C, Context: compile.ContextForeign, Stack: compile.StackPolicy{Practice: abi.StackPlatform, BytesAvailable: 640}}
	host, err := bindIntTemplates([]intNativeTemplate{{name: "host", template: nativeTestTemplate(t, "", fn)}})
	if err != nil {
		t.Fatal(err)
	}
	defer host.close()
	entry, err := host.codes["host"].EntryAddress()
	if err != nil {
		t.Fatal(err)
	}
	object := new(uint64)
	*object = 41
	var pin runtime.Pinner
	pin.Pin(object)
	defer pin.Unpin()
	objectAddress := uintptr(unsafe.Pointer(object))
	b, err := bindIntTemplatesWithExternal(
		[]intNativeTemplate{{name: "call", template: nativeTestTemplate(t, "foreign", fn)}},
		map[string]frontend.NativeDataObject{"pointers": {Size: 16, Align: 8, Addresses: []frontend.NativeDataAddress{
			{Symbol: "foreign", Function: true}, {Offset: 8, Symbol: "external_object", Addend: 1},
		}}},
		map[string]uintptr{"foreign": entry}, map[string]uintptr{"external_object": objectAddress},
	)
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	got, err := b.codes["call"].Call(5)
	if err != nil || got != 6 {
		t.Fatalf("external function: got %d, %v; want 6", got, err)
	}
	base := uintptr(unsafe.Pointer(&b.data[0][0]))
	offset := int((-base) & 7)
	pointers := b.data[0][offset : offset+16]
	if got := binary.LittleEndian.Uint64(pointers); got != uint64(entry) {
		t.Fatalf("function fixup = %#x, want %#x", got, entry)
	}
	if got := binary.LittleEndian.Uint64(pointers[8:]); got != uint64(objectAddress)+1 {
		t.Fatalf("object fixup = %#x, want %#x", got, objectAddress+1)
	}
}

func TestBindExternalErrors(t *testing.T) {
	testNativePlatform(t)
	fn := compile.Func{ABI: abi.C, Context: compile.ContextForeign, Stack: compile.StackPolicy{Practice: abi.StackPlatform, BytesAvailable: 640}}
	tmpl := nativeTestTemplate(t, "", fn)
	data := map[string]frontend.NativeDataObject{"data": {Size: 8, Align: 8}}
	for _, tt := range []struct{ functions, objects map[string]uintptr }{
		{map[string]uintptr{"": 1}, nil}, {map[string]uintptr{"f": 0}, nil},
		{nil, map[string]uintptr{"": 1}}, {nil, map[string]uintptr{"o": 0}},
		{map[string]uintptr{"native": 1}, nil}, {nil, map[string]uintptr{"native": 1}},
		{map[string]uintptr{"data": 1}, nil}, {nil, map[string]uintptr{"data": 1}},
		{map[string]uintptr{"same": 1}, map[string]uintptr{"same": 2}},
	} {
		if b, err := bindIntTemplatesWithExternal([]intNativeTemplate{{name: "native", template: tmpl}}, data, tt.functions, tt.objects); err == nil {
			b.close()
			t.Fatalf("accepted functions %v objects %v", tt.functions, tt.objects)
		}
	}
}

func TestBindExternalObjectAccess(t *testing.T) {
	testNativePlatform(t)
	fn := compile.Func{ABI: abi.C, Context: compile.ContextForeign, Stack: compile.StackPolicy{Practice: abi.StackPlatform, BytesAvailable: 640}}
	builder := nyanjit.NewBuilder()
	address := builder.Symbol("external")
	old := builder.Load64(address)
	builder.Store64(address, builder.Add(old, builder.Const(1)))
	builder.Return(old)
	program, err := builder.Finish()
	if err != nil {
		t.Fatal(err)
	}
	target, err := compile.NewTarget(compile.TargetSpec{})
	if err != nil {
		t.Fatal(err)
	}
	unit, err := compile.Lower(target, program, fn)
	if err != nil {
		t.Fatal(err)
	}
	tmpl, err := unit.Template()
	if err != nil {
		t.Fatal(err)
	}
	value := new(uint64)
	*value = 7
	var pin runtime.Pinner
	pin.Pin(value)
	defer pin.Unpin()
	b, err := bindIntTemplatesWithExternal([]intNativeTemplate{{name: "read", template: tmpl}}, nil, nil, map[string]uintptr{"external": uintptr(unsafe.Pointer(value))})
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	got, err := b.codes["read"].Call()
	if err != nil || got != 7 || *value != 8 {
		t.Fatalf("got %d, value %d, error %v", got, *value, err)
	}
}
