package nyancc

import (
	"fmt"
	"strings"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/moriyoshi/nyanjit/ir"
	"github.com/nyanjit/nyancc/internal/frontend"
)

const goAssemblyTLSStateSymbol = "c:tls:state"

// The first slot holds the pthread key, followed by libc function addresses.
// The ordering is shared by the emitted Go initializer and native getter.
const (
	tlsKeySlot = iota
	tlsGetSlot
	tlsSetSlot
	tlsAllocateSlot
	tlsCopySlot
	tlsAbortSlot
	tlsStateSlots
)

func goAssemblyThreadLocals(target compile.Target, objects []goAssemblyObject) ([]objectFunction, []goAssemblyObject, error) {
	var threadLocals []frontend.LinkedIntObject
	for _, object := range objects {
		if object.Declaration.ThreadLocal {
			threadLocals = append(threadLocals, object.LinkedIntObject)
		}
	}
	if len(threadLocals) == 0 {
		return nil, objects, nil
	}
	initializers := make(map[string]frontend.NativeDataObject, len(threadLocals))
	var data []goAssemblyObject
	for _, object := range objects {
		if object.Declaration.ThreadLocal {
			initializers[object.Symbol] = object.image
		} else {
			data = append(data, object)
		}
	}
	layout, err := layoutThreadLocalObjects(threadLocals, initializers)
	if err != nil {
		return nil, nil, err
	}
	// The initial bytes can reside at any alignment. The allocation for
	// each thread uses the actual TLS alignment, including over-alignment.
	image := initializers[tlsImageSymbol]
	image.Align = 1
	data = append(data, goAssemblyObject{
		LinkedIntObject: frontend.LinkedIntObject{Symbol: tlsImageSymbol, Declaration: &frontend.IntObjectDecl{Name: "TLS initializers"}},
		image:           image,
	})

	getter, err := compileGoAssemblyNativeFunction(target, tlsGetterSymbol, goAssemblyTLSGetter(layout))
	if err != nil {
		return nil, nil, err
	}
	functions := []objectFunction{getter}
	// Native lowering already calls an accessor for each TLS symbol. Keep
	// those references while sharing allocation and initialization.
	for _, object := range threadLocals {
		b := nyanjit.NewBuilder()
		base := b.CallC(b.Load64(b.Symbol(tlsGetterSymbol)))
		b.Return(b.Add(base, b.ConstBits(64, uint64(layout.offsets[object.Symbol]))))
		accessor, err := compileGoAssemblyNativeFunction(target, object.Symbol, b)
		if err != nil {
			return nil, nil, err
		}
		functions = append(functions, accessor)
	}
	return functions, data, nil
}

func goAssemblyTLSGetter(layout tlsLayout) *nyanjit.Builder {
	b := nyanjit.NewBuilder()
	state := b.Symbol(goAssemblyTLSStateSymbol)
	load := func(slot int) nyanjit.Value {
		return b.Load64(b.Add(state, b.ConstNative(uint64(slot*8))))
	}
	call := func(slot int, args ...nyanjit.Value) nyanjit.Value {
		return b.CallC(load(slot), args...)
	}
	key := load(tlsKeySlot)
	existing := call(tlsGetSlot, key)
	allocate, failed := b.NewLabel(), b.NewLabel()
	b.Branch(b.IsZero(existing), allocate)
	b.Return(existing)

	b.Bind(allocate)
	slot := nyanjit.StackData[uint64](b)
	size := b.ConstNative(uint64(layout.size))
	status := call(tlsAllocateSlot, slot.Addr(), b.ConstNative(uint64(max(layout.align, 8))), size)
	b.Branch(b.CompareImmediate(b.CastUnsigned(status, 32), ir.BranchNotEqual, 0), failed)
	address := slot.Load()
	call(tlsCopySlot, address, b.Symbol(tlsImageSymbol), size)
	status = call(tlsSetSlot, key, address)
	b.Branch(b.CompareImmediate(b.CastUnsigned(status, 32), ir.BranchNotEqual, 0), failed)
	b.Return(address)

	b.Bind(failed)
	call(tlsAbortSlot)
	b.Return(b.ConstBits(64, 0)) // abort does not return
	return b
}

func compileGoAssemblyNativeFunction(target compile.Target, symbol string, builder *nyanjit.Builder) (objectFunction, error) {
	program, err := builder.Finish()
	if err != nil {
		return objectFunction{}, fmt.Errorf("build Go assembly function %q: %w", symbol, err)
	}
	config := compile.Func{
		ABI: abi.C, Context: compile.ContextExternal,
		Stack: compile.StackPolicy{Practice: abi.StackPlatform, BytesAvailable: 4096},
	}
	stub, err := compileIntTemplate(target, loweredIntFunction{program: program}, config, symbol)
	if err != nil {
		return objectFunction{}, fmt.Errorf("compile Go assembly function %q: %w", symbol, err)
	}
	return objectFunction{name: stub.name, internal: true, template: stub.template}, nil
}

func writeGoAssemblyTLSInit(out *strings.Builder, prefix string) {
	// Keep both handles open for the lifetime of the process so the
	// pthread key can use libc free as its native thread-exit destructor.
	fmt.Fprintf(out, "\tlibc, err := %[1]sPureGo.Dlopen(\"libc.so.6\", %[1]sPureGo.RTLD_NOW|%[1]sPureGo.RTLD_LOCAL)\n", prefix)
	out.WriteString("\tif err != nil { panic(err) }\n")
	fmt.Fprintf(out, "\tpthread, err := %[1]sPureGo.Dlopen(\"libpthread.so.0\", %[1]sPureGo.RTLD_NOW|%[1]sPureGo.RTLD_LOCAL)\n", prefix)
	out.WriteString("\tif err != nil { panic(err) }\n")
	fmt.Fprintf(out, "\tlookup := func(library uintptr, name string) uintptr {\n\t\taddress, err := %sPureGo.Dlsym(library, name)\n\t\tif err != nil { panic(err) }\n\t\treturn address\n\t}\n", prefix)
	fmt.Fprintf(out, "\tstate := %sTLSState()\n", prefix)
	fmt.Fprintf(out, "\tstate[%d] = lookup(pthread, \"pthread_getspecific\")\n", tlsGetSlot)
	fmt.Fprintf(out, "\tstate[%d] = lookup(pthread, \"pthread_setspecific\")\n", tlsSetSlot)
	fmt.Fprintf(out, "\tstate[%d] = lookup(libc, \"posix_memalign\")\n", tlsAllocateSlot)
	fmt.Fprintf(out, "\tstate[%d] = lookup(libc, \"memcpy\")\n", tlsCopySlot)
	fmt.Fprintf(out, "\tstate[%d] = lookup(libc, \"abort\")\n", tlsAbortSlot)
	out.WriteString("\tvar keyCreate func(*uint32, uintptr) int32\n\tvar key uint32\n")
	fmt.Fprintf(out, "\t%sPureGo.RegisterFunc(&keyCreate, lookup(pthread, \"pthread_key_create\"))\n", prefix)
	out.WriteString("\tif keyCreate(&key, lookup(libc, \"free\")) != 0 { panic(\"Nyancc could not create a thread-local storage key\") }\n")
	fmt.Fprintf(out, "\tstate[%d] = uintptr(key)\n", tlsKeySlot)
}

func writeGoAssemblyTLSState(out *strings.Builder, arch, prefix string) {
	fmt.Fprintf(out, "GLOBL nyancc_tls_state<>(SB), NOPTR, $%d\n\n", tlsStateSlots*8)
	fmt.Fprintf(out, "TEXT ·%sTLSState(SB), NOSPLIT|NOFRAME, $0-8\n", prefix)
	if arch == "amd64" {
		out.WriteString("\tLEAQ nyancc_tls_state<>(SB), AX\n\tMOVQ AX, ret+0(FP)\n")
	} else {
		out.WriteString("\tMOVD $nyancc_tls_state<>(SB), R0\n\tMOVD R0, ret+0(FP)\n")
	}
	out.WriteString("\tRET\n\n")
}
