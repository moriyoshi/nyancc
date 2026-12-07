package nyancc

// Bounded execution of generated reference programs.
//
// The fuzzers compile random C programs with gcc and run them as an oracle. A
// generated program can loop for ever (a bug in the generator or in gcc), and
// when the test binary dies first (a timeout, an OOM kill, a closed session)
// the program is re-parented to init and spins at 100% CPU for days.
// boundedCommand puts the child in its own process group, asks the kernel to
// kill it when the test process goes away (Pdeathsig), and kills the whole
// group when the time limit expires.

import (
	"context"
	"os/exec"
	"syscall"
	"time"
)

// boundedCommand returns a command for the program at path that is killed
// with its process group after limit, or when the test process dies. The
// caller calls cancel when the command has finished.
func boundedCommand(limit time.Duration, path string, args ...string) (cmd *exec.Cmd, ctx context.Context, cancel context.CancelFunc) {
	ctx, cancel = context.WithTimeout(context.Background(), limit)
	cmd = exec.CommandContext(ctx, path, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	return cmd, ctx, cancel
}
