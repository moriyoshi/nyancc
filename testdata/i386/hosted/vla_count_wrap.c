/* The counting allocator of vla_count.c (gcc -m32; linked with
   -Wl,--wrap=posix_memalign -Wl,--wrap=free). */
#include <stddef.h>
#include <stdint.h>
int __real_posix_memalign(void **, size_t, size_t);
void __real_free(void *);
static long allocs, frees, misaligned;
int __wrap_posix_memalign(void **out, size_t alignment, size_t size) {
	int r = __real_posix_memalign(out, alignment, size);
	if (r == 0) {
		allocs++;
		if (((uintptr_t)*out & (alignment - 1)) != 0) misaligned++;
	}
	return r;
}
void __wrap_free(void *p) {
	if (p) frees++;
	__real_free(p);
}
void counts(long *a, long *f, long *live, long *m) { *a = allocs; *f = frees; *live = allocs - frees; *m = misaligned; }
