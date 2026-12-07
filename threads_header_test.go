package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"testing"
)

func TestThreadsHeaderTargetABI(t *testing.T) {
	for _, tc := range []struct{ arch, mutexSize string }{{"amd64", "40"}, {"arm64", "48"}} {
		t.Run(tc.arch, func(t *testing.T) {
			source := `
#include <threads.h>
#include <time.h>
#include <threads.h>
static_assert(sizeof(thrd_t) == 8 && alignof(thrd_t) == 8);
static_assert(sizeof(tss_t) == 4 && alignof(tss_t) == 4);
static_assert(sizeof(once_flag) == 4 && alignof(once_flag) == 4);
static_assert(sizeof(mtx_t) == ` + tc.mutexSize + ` && alignof(mtx_t) == 8);
static_assert(sizeof(cnd_t) == 48 && alignof(cnd_t) == 8);
static_assert(sizeof(struct timespec) == 16 && alignof(struct timespec) == 8);
static_assert(thrd_success == 0 && thrd_busy == 1 && thrd_error == 2 && thrd_nomem == 3 && thrd_timedout == 4);
static_assert(mtx_plain == 0 && mtx_recursive == 1 && mtx_timed == 2);
static_assert(TSS_DTOR_ITERATIONS == 4 && TIME_UTC == 1);
once_flag flag = ONCE_FLAG_INIT;
thread_local int object;
`
			tokens, err := frontend.PreprocessSourceForTarget(source, SourceOptions{IncludeFS: StandardHeaders()}, frontend.TargetFor(tc.arch))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := frontend.ParseIntTranslationUnitForTarget(tokens, frontend.TargetFor(tc.arch)); err != nil {
				t.Fatal(err)
			}
		})
	}
}
