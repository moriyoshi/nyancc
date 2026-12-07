package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"testing"
)

func TestSetjmpHeaderTargets(t *testing.T) {
	const source = `
#include <setjmp.h>
#include <setjmp.h>
#include <stddef.h>
#ifndef setjmp
#error setjmp must be defined
#endif
static_assert(__STDC_VERSION_SETJMP_H__ == 202311L);
static_assert(sizeof(jmp_buf) == EXPECTED_SIZE);
static_assert(_Alignof(jmp_buf) == 8);
static_assert(offsetof(struct __nyancc_jmp_buf, __record) == 0);
static_assert(offsetof(struct __nyancc_jmp_buf, __magic) == 24);
static_assert(offsetof(struct __nyancc_jmp_buf, __thread) == 32);
static_assert(offsetof(struct __nyancc_jmp_buf, __frame) == 40);
static_assert(offsetof(struct __nyancc_jmp_buf, __mask_was_saved) == 48);
static_assert(offsetof(struct __nyancc_jmp_buf, __saved_mask) == 56);
static_assert(_Generic(&siglongjmp, void (*)(struct __nyancc_jmp_buf *, int): 1, default: 0));
static_assert(_Generic(&_longjmp, void (*)(struct __nyancc_jmp_buf *, int): 1, default: 0));
static_assert(sizeof(sigjmp_buf) == sizeof(jmp_buf));
static_assert(_Generic(&longjmp, void (*)(struct __nyancc_jmp_buf *, int): 1, default: 0));
static jmp_buf env;
void restore(void) { longjmp(env, 1); }
void save(void) { if (setjmp(env) == 0) restore(); }
void save_underscore(void) { if (_setjmp(env) == 0) restore(); }
void save_mask(sigjmp_buf e) { if (sigsetjmp(e, 1) == 0) siglongjmp(e, 2); }
`
	for _, target := range []struct {
		arch, sizes string
	}{
		{"amd64", "#define EXPECTED_SIZE 200\n"},
		{"arm64", "#define EXPECTED_SIZE 312\n"},
	} {
		t.Run(target.arch, func(t *testing.T) {
			tokens, err := frontend.PreprocessSourceForTarget(target.sizes+source, SourceOptions{IncludeFS: StandardHeaders()}, frontend.TargetFor(target.arch))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := frontend.ParseIntTranslationUnitForTarget(tokens, frontend.TargetFor(target.arch)); err != nil {
				t.Fatal(err)
			}
		})
	}
}
