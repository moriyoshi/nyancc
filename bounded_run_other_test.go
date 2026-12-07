//go:build !linux

package nyancc

import (
	"context"
	"os/exec"
	"time"
)

// boundedCommand is the portable form: a time limit only (see
// bounded_run_linux_test.go).
func boundedCommand(limit time.Duration, path string, args ...string) (cmd *exec.Cmd, ctx context.Context, cancel context.CancelFunc) {
	ctx, cancel = context.WithTimeout(context.Background(), limit)
	return exec.CommandContext(ctx, path, args...), ctx, cancel
}
