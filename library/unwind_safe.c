/* Unwind-safe qsort, bsearch and call_once (docs/DESIGN-unwind.md, 3.1).

   A program that includes <stdunwind.h> has its references to qsort, bsearch
   and call_once bound to the functions below (standard_library.go,
   bindUnwindSafeLibrary).  They are ordinary nyancc functions that take part in
   the unwind chain: a callback that raises passes through them, and what they
   hold (the scratch buffer, the state of call_once) is released by a clean-up
   attribute while the raise unwinds.

   qsort is a merge sort with a scratch buffer of half the array (insertion
   sort for runs of up to INSERT elements).  The comparator is the only code
   that can raise, and it is called only at points where the array is in a
   known state, which one clean-up function (qs_finish) puts right again, so
   when a raise leaves qsort the array holds exactly the original elements,
   each once, in some order:
     - merge: the left run lives in the scratch buffer and is merged into the
       array front to back; the unmerged part of the left run [tp, te) always
       fits exactly in the gap [out, rp) before the right run, so the clean-up
       copies it back to out;
     - insertion: the element being inserted lives in scratch[0] and leaves a
       hole in the array; the clean-up copies it into the hole;
     - heap sort (used when no scratch buffer can be had): only swaps, which
       call nothing, so every comparator call sees a permutation.
   Nothing is read or written outside [base, base + n * size) whatever the
   comparator answers: every loop is bounded by element counts, never by the
   comparator's results. */
#include <stddef.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

/* A handler must not call these (docs/DESIGN-unwind.md 2.4): qsort and
   bsearch run arbitrary code and may allocate, call_once takes a lock. */
void __nyancc_asu_check(const char *);

#define INSERT 7
#define STACK_SCRATCH 512
#define MAX_SCRATCH (256UL << 20)

struct qs {
    char *tmp;
    size_t size;
    int (*cmp)(const void *, const void *);
    int mode;
    int word;
    char *out, *tp, *te; /* mode 1: the unmerged left run [tp, te), next output slot out */
    char *hole;          /* mode 2: the free slot of the insertion */
    _Alignas(16) char buf[STACK_SCRATCH];
};

#define MERGING 1
#define INSERTING 2

static void copy(struct qs *c, char *d, const char *s) {
    size_t n = c->size;
    if (c->word == 8) {
        if (n == 8) {
            *(uint64_t *)d = *(const uint64_t *)s;
            return;
        }
        for (size_t i = 0; i < n; i += 8)
            *(uint64_t *)(d + i) = *(const uint64_t *)(s + i);
    } else if (c->word == 4) {
        if (n == 4) {
            *(uint32_t *)d = *(const uint32_t *)s;
            return;
        }
        for (size_t i = 0; i < n; i += 4)
            *(uint32_t *)(d + i) = *(const uint32_t *)(s + i);
    } else {
        memcpy(d, s, n);
    }
}

/* Runs on every exit, normal or by a raise: puts the array back in order if a
   comparator call was cut short, then releases the scratch buffer. */
static void qs_finish(struct qs *c) {
    if (c->mode == MERGING)
        memcpy(c->out, c->tp, (size_t)(c->te - c->tp));
    else if (c->mode == INSERTING)
        copy(c, c->hole, c->tmp);
    c->mode = 0;
#ifndef NYANCC_FREESTANDING
    if (c->tmp != 0 && c->tmp != c->buf)
        free(c->tmp);
#endif
    c->tmp = 0;
}

static void insertion(struct qs *c, char *lo, size_t n) {
    size_t sz = c->size;
    for (size_t k = 1; k < n; k++) {
        char *key = lo + k * sz;
        if (c->cmp(key - sz, key) <= 0)
            continue;
        copy(c, c->tmp, key);
        size_t hole = k;
        c->mode = INSERTING;
        for (;;) {
            copy(c, lo + hole * sz, lo + (hole - 1) * sz);
            hole--;
            c->hole = lo + hole * sz;
            if (hole == 0 || c->cmp(lo + (hole - 1) * sz, c->tmp) <= 0)
                break;
        }
        copy(c, c->hole, c->tmp);
        c->mode = 0;
    }
}

static void merge(struct qs *c, char *lo, size_t n1, size_t n2) {
    size_t sz = c->size;
    char *mid = lo + n1 * sz;
    if (c->cmp(mid - sz, mid) <= 0)
        return;
    memcpy(c->tmp, lo, n1 * sz);
    char *tp = c->tmp, *te = tp + n1 * sz, *rp = mid, *re = mid + n2 * sz, *out = lo;
    c->te = te;
    c->mode = MERGING;
    while (tp < te && rp < re) {
        c->tp = tp;
        c->out = out;
        if (c->cmp(tp, rp) <= 0) {
            copy(c, out, tp);
            tp += sz;
        } else {
            copy(c, out, rp);
            rp += sz;
        }
        out += sz;
    }
    c->mode = 0;
    if (tp < te)
        memcpy(out, tp, (size_t)(te - tp));
}

static void msort(struct qs *c, char *lo, size_t n) {
    if (n <= INSERT) {
        insertion(c, lo, n);
        return;
    }
    size_t n1 = n / 2;
    msort(c, lo, n1);
    msort(c, lo + n1 * c->size, n - n1);
    merge(c, lo, n1, n - n1);
}

static void swap(char *a, char *b, size_t n) {
    char buf[256];
    while (n != 0) {
        size_t k = n < sizeof buf ? n : sizeof buf;
        memcpy(buf, a, k);
        memcpy(a, b, k);
        memcpy(b, buf, k);
        a += k;
        b += k;
        n -= k;
    }
}

static void sift(struct qs *c, char *base, size_t root, size_t n) {
    size_t sz = c->size;
    while (root < n / 2) {
        size_t child = 2 * root + 1;
        if (child + 1 < n && c->cmp(base + child * sz, base + (child + 1) * sz) < 0)
            child++;
        if (c->cmp(base + root * sz, base + child * sz) >= 0)
            return;
        swap(base + root * sz, base + child * sz, sz);
        root = child;
    }
}

static void heapsort_in_place(struct qs *c, char *base, size_t n) {
    for (size_t i = n / 2; i-- > 0;)
        sift(c, base, i, n);
    for (size_t end = n; --end > 0;) {
        swap(base, base + end * c->size, c->size);
        sift(c, base, 0, end);
    }
}

void __nyanccsafe_qsort(void *base, size_t n, size_t size, int (*cmp)(const void *, const void *)) {
    __nyancc_asu_check("qsort");
    /* An array that cannot exist (n * size overflows) is undefined; nothing is done. */
    if (n < 2 || size == 0 || base == 0 || n > (size_t)-1 / size)
        return;
    [[nyancc::cleanup(qs_finish)]] struct qs c = {0};
    c.size = size;
    c.cmp = cmp;
    size_t half = n / 2 + n % 2;
    if (half <= sizeof c.buf / size)
        c.tmp = c.buf;
#ifndef NYANCC_FREESTANDING
    else if (half <= MAX_SCRATCH / size)
        c.tmp = malloc(half * size);
#endif
    if (c.tmp == 0) {
        heapsort_in_place(&c, base, n);
        return;
    }
    if (size % 8 == 0 && ((uintptr_t)base & 7) == 0 && ((uintptr_t)c.tmp & 7) == 0)
        c.word = 8;
    else if (size % 4 == 0 && ((uintptr_t)base & 3) == 0 && ((uintptr_t)c.tmp & 3) == 0)
        c.word = 4;
    msort(&c, base, n);
}

void *__nyanccsafe_bsearch(const void *key, const void *base, size_t n, size_t size, int (*cmp)(const void *, const void *)) {
    __nyancc_asu_check("bsearch");
    const char *p = base;
    while (n != 0) {
        size_t mid = n / 2;
        const char *e = p + mid * size;
        int r = cmp(key, e);
        if (r == 0)
            return (void *)e;
        if (r < 0) {
            n = mid;
        } else {
            p = e + size;
            n -= mid + 1;
        }
    }
    return 0;
}

#ifndef NYANCC_FREESTANDING
#include <stdatomic.h>
#include <threads.h>

/* once_flag.__data: 0 not run, 1 running, 2 done. */
struct once_guard {
    _Atomic int *state;
    int done;
};

static void once_finish(struct once_guard *g) {
    atomic_store(g->state, g->done ? 2 : 0);
}

void __nyanccsafe_call_once(once_flag *flag, void (*fn)(void)) {
    __nyancc_asu_check("call_once");
    _Atomic int *state = (_Atomic int *)&flag->__data;
    if (atomic_load_explicit(state, memory_order_acquire) == 2)
        return;
    for (;;) {
        int expected = 0;
        if (atomic_compare_exchange_strong(state, &expected, 1)) {
            [[nyancc::cleanup(once_finish)]] struct once_guard g = {state, 0};
            fn();
            g.done = 1;
            return;
        }
        if (expected == 2)
            return;
        thrd_yield();
    }
}
#endif
