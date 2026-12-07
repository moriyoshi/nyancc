//go:build linux && amd64

package nyancc

import (
	"encoding/binary"
	"runtime"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
)

func TestAMD64OutboundOveralignedStackExecution(t *testing.T) {
	// Return the first stack word plus (address of that word modulo 64).
	calleeBytes := []byte{0x48, 0x8d, 0x44, 0x24, 0x08, 0x83, 0xe0, 0x3f, 0x48, 0x03, 0x44, 0x24, 0x08, 0xc3}
	callee, err := execution.NewCode(calleeBytes, execution.CodeOptions{ABI: abi.C, Foreign: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer callee.Close()
	entry, err := callee.EntryAddress()
	if err != nil {
		t.Fatal(err)
	}
	for _, result := range []abiRecordReturn{{}, {gp: 1}} {
		code, frame, err := outboundCallAMD64(0, 0, 8, 64, result)
		if err != nil {
			t.Fatal(err)
		}
		adapter, err := execution.NewCode(code, execution.CodeOptions{ABI: abi.C, Signature: wordSignature(2), Foreign: true, StackBytes: frame}, nil)
		if err != nil {
			t.Fatal(err)
		}
		slots := make([]byte, vaCaptureSize+64)
		out := make([]byte, abiResultSize)
		binary.LittleEndian.PutUint64(slots[vaCaptureSize:], 42)
		if result.gp != 0 {
			// Keep the result buffer live through the generated call.
			binary.LittleEndian.PutUint64(slots[vaCaptureReturn:], uint64(execution.Words(&out[0])[0]))
		}
		got, err := adapter.Call(execution.Words(entry, &slots[0])...)
		runtime.KeepAlive(out)
		if result.gp != 0 {
			got = uintptr(binary.LittleEndian.Uint64(out))
		}
		if err != nil || got != 42 {
			t.Fatalf("result %+v: got %d, %v; want 42", result, got, err)
		}
		adapter.Close()
	}
}
