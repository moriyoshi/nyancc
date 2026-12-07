//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestProgramC11Threads(t *testing.T) {
	const source = `
#include <threads.h>
static thread_local int state = 7;
static mtx_t lock;
static tss_t key;
static once_flag once = ONCE_FLAG_INIT;
static int initializations;
static int total;
static void initialize(void) { initializations++; }

static int worker(void *argument) {
    int *value = argument;
    call_once(&once, initialize);
    if (tss_set(key, argument) != thrd_success || tss_get(key) != argument)
        return -1;
    int initial = state++;
    if (mtx_lock(&lock) != thrd_success) return -2;
    total += *value + initial;
    if (mtx_unlock(&lock) != thrd_success) return -3;
    return state;
}

int check_threads(void) {
    thrd_t a, b;
    int x = 11, y = 12, ar = 0, br = 0;
    state = 91;
    total = 0;
    if (mtx_init(&lock, mtx_plain) != thrd_success) return 0;
    if (tss_create(&key, nullptr) != thrd_success) { mtx_destroy(&lock); return 0; }
    if (thrd_create(&a, worker, &x) != thrd_success) {
        tss_delete(key); mtx_destroy(&lock); return 0;
    }
    int started = thrd_create(&b, worker, &y) == thrd_success;
    int joined_a = thrd_join(a, &ar) == thrd_success;
    int joined_b = started ? thrd_join(b, &br) == thrd_success : 0;
    tss_delete(key);
    mtx_destroy(&lock);
    return joined_a && joined_b && ar == 8 && br == 8 && total == 37 && state == 91 && initializations == 1;
}

int check_timeout(void) {
    mtx_t mutex;
    cnd_t condition;
    struct timespec epoch = {0, 0};
    if (mtx_init(&mutex, mtx_plain) != thrd_success) return 0;
    if (cnd_init(&condition) != thrd_success) { mtx_destroy(&mutex); return 0; }
    int locked = mtx_lock(&mutex) == thrd_success;
    int timed_out = locked && cnd_timedwait(&condition, &mutex, &epoch) == thrd_timedout;
    int unlocked = locked && mtx_unlock(&mutex) == thrd_success;
    cnd_destroy(&condition);
    mtx_destroy(&mutex);
    return timed_out && unlocked;
}
`
	for _, entry := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(entry.name, func(t *testing.T) {
			program, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, entry.flavor)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := program.Close(); err != nil {
					t.Error(err)
				}
			}()
			assertProgramResult(t, program, "check_threads", 1)
			assertProgramResult(t, program, "check_timeout", 1)
		})
	}
}
