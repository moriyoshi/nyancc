package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"testing"
)

func TestSignalHeaderTargets(t *testing.T) {
	const source = `
#include <signal.h>
#include <signal.h>
#include <stdint.h>
static_assert(sizeof(sig_atomic_t) == sizeof(int));
static_assert(SIGABRT == 6 && SIGFPE == 8 && SIGILL == 4);
static_assert(SIGINT == 2 && SIGSEGV == 11 && SIGTERM == 15);
static_assert(_Generic(SIG_DFL, void (*)(int): 1, default: 0));
static_assert(_Generic(SIG_IGN, void (*)(int): 1, default: 0));
static_assert(_Generic(SIG_ERR, void (*)(int): 1, default: 0));
static_assert(_Generic(signal(SIGTERM, SIG_IGN), void (*)(int): 1, default: 0));
static_assert(_Generic(raise(SIGTERM), int: 1, default: 0));
`
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			tokens, err := frontend.PreprocessSourceForTarget(source, SourceOptions{IncludeFS: StandardHeaders()}, frontend.TargetFor(arch))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := frontend.ParseIntTranslationUnitForTarget(tokens, frontend.TargetFor(arch)); err != nil {
				t.Fatal(err)
			}
		})
	}
}
