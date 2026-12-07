package nyancc

import (
	"fmt"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/moriyoshi/nyanjit/backend/goregister"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/moriyoshi/nyanjit/ir"
	"golang.org/x/sys/unix"
)

const tlsTrackThreadSymbol = "c:tls:track"

// tlsTrackingTemplate builds track(void **head, void (*free)(void *)), called
// with the TLS mutex held. A pidfd becomes readable when its thread exits;
// POLLHUP also denotes an exited and reaped thread. Other events and syscall
// failures do not establish that the thread has exited, so retain those nodes.
func tlsTrackingTemplate(target compile.Target) (intNativeTemplate, error) {
	var ppoll, closeFD, gettid, pidfdOpen uintptr
	switch target.Architecture() {
	case "amd64":
		ppoll, closeFD, gettid, pidfdOpen = 271, 3, 186, 434
	case "arm64":
		ppoll, closeFD, gettid, pidfdOpen = 73, 57, 178, 434
	default:
		return intNativeTemplate{}, fmt.Errorf("TLS tracking is unavailable on %s", target.Architecture())
	}
	b := nyanjit.NewBuilder()
	head, free := b.ParamBits(64), b.ParamBits(64)
	zero := b.ConstBits(64, 0)
	pollfd := nyanjit.StackData[uint64](b).Addr()
	timeout := nyanjit.StackData[[2]uint64](b).Addr()
	// This template is for the 64-bit targets: system calls take 64-bit values.
	pollfd64, timeout64 := b.CastUnsigned(pollfd, 64), b.CastUnsigned(timeout, 64)
	cursor := b.Var(head)
	loop, check, advance, reclaim, open, failure := b.NewLabel(), b.NewLabel(), b.NewLabel(), b.NewLabel(), b.NewLabel(), b.NewLabel()
	b.Jump(loop)
	b.Bind(loop)
	link := b.Get(cursor)
	node := b.Load64(link)
	b.Branch(b.IsZero(node), open)
	fd := b.Load64(b.Add(node, b.ConstBits(64, tlsNodeFDOffset)))
	b.Branch(b.Compare(fd, ir.BranchLess, zero), advance)
	b.Jump(check)
	b.Bind(check)
	// struct pollfd is { int fd; short events; short revents; }.
	b.Store32(pollfd, b.CastUnsigned(fd, 32))
	b.Store16(b.Add(pollfd, b.ConstNative(4)), b.ConstBits(16, unix.POLLIN))
	b.Store16(b.Add(pollfd, b.ConstNative(6)), b.ConstBits(16, 0))
	b.Store64(timeout, zero)
	b.Store64(b.Add(timeout, b.ConstNative(8)), zero)
	result := b.Syscall(b.ConstBits(64, uint64(ppoll)), pollfd64, b.ConstBits(64, 1), timeout64, zero, zero)
	b.Branch(b.Compare(result, ir.BranchLessEqual, zero), advance)
	revents := b.Load16(b.Add(pollfd, b.ConstNative(6)))
	ready := b.And(revents, b.ConstBits(16, unix.POLLIN|unix.POLLHUP))
	b.Branch(b.IsZero(ready), advance)
	b.Jump(reclaim)
	b.Bind(reclaim)
	b.Store64(link, b.Load64(node))
	b.Syscall(b.ConstBits(64, uint64(closeFD)), fd)
	b.CallC(free, node)
	b.Jump(loop)
	b.Bind(advance)
	b.Set(cursor, node)
	b.Jump(loop)
	b.Bind(open)
	tid := b.Syscall(b.ConstBits(64, uint64(gettid)))
	newFD := b.Syscall(b.ConstBits(64, uint64(pidfdOpen)), tid, b.ConstBits(64, uint64(unix.O_EXCL)))
	b.Branch(b.Compare(newFD, ir.BranchLess, zero), failure)
	b.Return(newFD)
	b.Bind(failure)
	b.Return(b.ConstBits(64, ^uint64(0)))
	program, err := b.Finish()
	if err != nil {
		return intNativeTemplate{}, fmt.Errorf("build TLS tracking helper: %w", err)
	}
	config := compile.Func{ABI: abi.C, Context: compile.ContextExternal, Stack: compile.StackPolicy{Practice: abi.StackPlatform, BytesAvailable: 4096}}
	stub, err := compileIntTemplate(target, loweredIntFunction{program: program}, config, tlsTrackThreadSymbol)
	if err != nil {
		return intNativeTemplate{}, fmt.Errorf("encode TLS tracking helper: %w", err)
	}
	// Syscalls require external lowering; the helper has no relocations, and is
	// safe to invoke on the foreign stack used by the JIT.
	code, err := stub.template.Bytes(nil)
	if err != nil {
		return intNativeTemplate{}, fmt.Errorf("link TLS tracking helper: %w", err)
	}
	report := stub.template.Report()
	stub.template = execution.NewTemplate(code, report, nil, execution.CodeOptions{ABI: abi.C, Foreign: true, Signature: wordSignature(2), StackBytes: report.StackBytes(), WorkspaceBytes: report.WorkspaceBytes()}, goregister.Frame{})
	return stub, nil
}
