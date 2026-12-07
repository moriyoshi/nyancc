//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"os"
	"os/exec"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestHostedSignal(t *testing.T) {
	if os.Getenv("NYANCC_SIGNAL_TEST_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestHostedSignal$")
		cmd.Env = append(os.Environ(), "NYANCC_SIGNAL_TEST_CHILD=1")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("signal subprocess: %v\n%s", err, output)
		}
		return
	}
	requireJITHost(t)
	const source = `
#include <signal.h>
#include <errno.h>
static volatile sig_atomic_t caught;
static void handler(int sig) { caught = sig; }
int signal_check(void) {
    void (*old)(int) = signal(SIGTERM, handler);
    if (old == SIG_ERR) return 1;
    int raised = raise(SIGTERM);
    void (*previous)(int) = signal(SIGTERM, old);
    if (raised != 0 || previous != handler || caught != SIGTERM) return 2;
    old = signal(SIGTERM, SIG_IGN);
    if (old == SIG_ERR) return 3;
    raised = raise(SIGTERM);
    previous = signal(SIGTERM, old);
    if (raised != 0 || previous != SIG_IGN) return 4;
    errno = 0;
    if (signal(-1, SIG_IGN) != SIG_ERR || errno <= 0) return 5;
    if (raise(-1) == 0) return 6;
    return 0;
}
`
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, tc.flavor)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "signal_check", 0)
		})
	}
}
